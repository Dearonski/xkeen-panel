package monitor

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
	"xkeen-panel/internal/geoip"
	"xkeen-panel/internal/models"
	"xkeen-panel/internal/sse"
	"xkeen-panel/internal/version"
	"xkeen-panel/internal/xkeen"
)

const (
	// A probe travels through the VPN and terminates TLS at the far end, so it
	// needs more room than a plain connectivity check.
	healthProbeTimeout = 15 * time.Second

	// Minimum gap between exit rotations, so a service that blocks the whole
	// pool cannot make the panel cycle through it.
	rotationCooldown = 30 * time.Minute

	rotateAttempts = 4
)

type Watchdog struct {
	config       *models.Config
	subscription *xkeen.SubscriptionManager
	detector     *xkeen.Detector
	mu           sync.RWMutex
	active       bool
	failCount    int
	latencyHigh  int
	lastCheck    time.Time
	lastLatency  int
	connected    bool
	internet     bool
	proxyChecked bool
	probeAddr    string
	startTime    time.Time
	logs         []string
	logFile      *os.File
	eventBus     *sse.EventBus
	geoip        *geoip.Matcher
	blacklist    map[string]time.Time // keyed by RawURI, which survives reindexing

	health       *HealthChecker
	ticks        int
	badNodes     map[string]time.Time // pool tags an exit check condemned, by expiry
	lastRotation time.Time
	poolStore    *xkeen.PoolStore
	exits        *xkeen.ExitStore
	members      *xkeen.MemberStore
	trigger      chan struct{}
}

func NewWatchdog(cfg *models.Config, sub *xkeen.SubscriptionManager, det *xkeen.Detector) *Watchdog {
	return &Watchdog{
		config:       cfg,
		subscription: sub,
		detector:     det,
		active:       false, // off by default, switched on from the UI
		startTime:    time.Now(),
		lastLatency:  -1,
		blacklist:    make(map[string]time.Time),
		badNodes:     make(map[string]time.Time),
		trigger:      make(chan struct{}, 1),
		health:       NewHealthChecker(cfg.HealthCheckURLs, cfg.HealthFailThreshold, cfg.HealthQuorum),
	}
}

// SetPoolStore wires the store holding the pinned node, so a pin survives an
// Xray restart — the balancer override lives only in the core's memory.
func (w *Watchdog) SetPoolStore(store *xkeen.PoolStore) {
	w.poolStore = store
}

// SetEventBus wires the SSE event bus.
func (w *Watchdog) SetEventBus(bus *sse.EventBus) {
	w.eventBus = bus
}

// SetGeoIP wires the matcher used to geo-filter automatic switching.
func (w *Watchdog) SetGeoIP(m *geoip.Matcher) {
	w.geoip = m
}

// publishStatus pushes the current status over SSE.
func (w *Watchdog) publishStatus() {
	if w.eventBus != nil {
		w.eventBus.Publish(sse.Event{Type: "status", Data: w.GetStatus()})
	}
}

// Start runs the watchdog loop until ctx is cancelled.
func (w *Watchdog) Start(ctx context.Context) {
	// Open the log file
	if w.config.LogFile != "" {
		rotateLog(w.config.LogFile, 1<<20, 256<<10)
		f, err := os.OpenFile(w.config.LogFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
		if err != nil {
			log.Printf("Не удалось открыть лог-файл: %v", err)
		} else {
			w.logFile = f
		}
	}

	interval := time.Duration(w.config.CheckInterval) * time.Second
	if interval < 10*time.Second {
		interval = 120 * time.Second
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	w.writeLog("Watchdog запущен (интервал: %s)", interval)

	// Check once immediately
	w.check()

	for {
		select {
		case <-ctx.Done():
			w.writeLog("Watchdog остановлен")
			if w.logFile != nil {
				w.logFile.Close()
			}
			return
		case <-ticker.C:
			if w.IsActive() {
				w.check()
			}
		case <-w.trigger:
			w.check()
		}
	}
}

func (w *Watchdog) check() {
	// Mid-restart the core refuses connections, which says nothing about the node
	if xkeen.IsRestarting() {
		return
	}

	// Unpinned, the balancer sends the check through whatever node leastPing picks, and its failure would be blamed on the pinned one
	w.restorePin()

	proxy := w.proxyURL()
	latency, err := fetchLatency(w.config.CheckURL, proxy, 10*time.Second)

	// Only a direct request can tell a dead node from a dead uplink, and on a
	// dead uplink switching nodes is pointless churn
	internet := err == nil
	if err != nil && proxy != nil {
		_, directErr := fetchLatency(w.config.CheckURL, nil, 10*time.Second)
		internet = directErr == nil
	}

	w.mu.Lock()
	w.lastCheck = time.Now()
	w.proxyChecked = proxy != nil
	w.internet = internet

	if err != nil {
		w.connected = false
		w.lastLatency = -1
		w.latencyHigh = 0

		if !internet {
			w.failCount = 0
			w.mu.Unlock()
			w.writeLog("[FAIL] У роутера нет интернета (%v) — смена сервера не поможет", err)
			w.publishStatus()
			return
		}

		w.failCount++
		w.mu.Unlock()

		w.writeLog("[FAIL] Прокси не отвечает (%v), попытка %d/%d", err, w.failCount, w.config.MaxFails)
		w.publishStatus()

		if w.failCount >= w.config.MaxFails {
			w.handleFailover("прокси не отвечает", true)
		}
		return
	}

	w.connected = true
	w.lastLatency = latency
	w.failCount = 0

	// Proactive switch: the link is up but latency stays high
	proactive := false
	if w.config.LatencyAutoSwitch && w.config.LatencyThresholdMs > 0 && latency > w.config.LatencyThresholdMs {
		w.latencyHigh++
		if w.latencyHigh >= w.config.LatencySwitchCount {
			w.latencyHigh = 0
			proactive = true
		}
	} else {
		w.latencyHigh = 0
	}
	w.mu.Unlock()

	if proxy == nil {
		w.writeLog("[OK] Интернет есть (%dms), но прокси не проверен — нет локального входа в ядро", latency)
	} else {
		w.writeLog("[OK] Прокси работает (%dms)", latency)
	}
	w.publishStatus()

	// A pool refresh cannot make the pinned node faster, it only churns membership
	if proactive && w.detector.Topology().Mode != xkeen.TopologyPool {
		w.handleFailover(fmt.Sprintf("высокий пинг %dms подряд", latency), false)
		return
	}

	w.superviseExit(proxy)
}

// superviseExit keeps the pinned node in place and watches whether traffic
// through it actually reaches real services.
//
// Connectivity alone is not enough: an exit whose IP a CDN blocks answers
// generate_204 happily while SoundCloud returns 403 and Telegram never loads.
func (w *Watchdog) superviseExit(proxy *url.URL) {
	top := w.detector.Topology()
	if top.Mode != xkeen.TopologyPool {
		return
	}

	rt := w.detector.Runtime()

	if w.poolStore != nil {
		w.superviseP(rt, top)
	}

	w.ticks++
	every := w.config.HealthCheckEvery
	if every < 1 {
		every = 5
	}
	if w.ticks%every != 0 {
		return
	}

	// Probing services over the direct link would judge the router's ISP, not the exit node
	if proxy == nil {
		return
	}

	for _, verdict := range w.health.Probe(healthProbeTimeout, proxy) {
		if !verdict.OK {
			w.writeLog("[HEALTH] %s", verdict)
		}
	}

	if !w.health.ExitLooksBlocked() {
		return
	}

	// Some services turn away every datacentre IP, so rotating would never fix
	// them and the pool would just spin. One rotation per cooldown at most.
	w.mu.RLock()
	since := time.Since(w.lastRotation)
	w.mu.RUnlock()
	if !w.lastRotation.IsZero() && since < rotationCooldown {
		w.writeLog("[HEALTH] Через ноду не работают %d сервис(а), но смена выхода уже была %s назад — жду",
			len(w.health.Failing()), since.Truncate(time.Minute))
		return
	}

	w.writeLog("[HEALTH] Через текущую ноду не работают: %s — меняю выход",
		strings.Join(w.health.Failing(), ", "))
	w.rotateExit(rt, top)
}

// superviseP.in keeps the pin meaningful. Three things can break it and each
// needs a different answer:
//
//   - the tag left the pool, or a refresh put a different server behind it —
//     the stored pin now means something else, so re-pin from scratch
//   - the core restarted and dropped the override — re-apply it
//   - nothing is pinned yet — pin the best node
func (w *Watchdog) superviseP(rt xkeen.Runtime, top xkeen.Topology) {
	state := w.poolStore.Get()

	if state.PinnedTag == "" {
		tag, err := w.pinBest(rt, top)
		if err != nil {
			w.writeLog("[PIN] Не удалось закрепить ноду: %v", err)
			return
		}
		w.writeLog("[PIN] Трафик закреплён за нодой %s", tag)
		return
	}

	if xkeen.PinDrifted(w.config.OutboundsFile, top.Selector(), state.PinnedTag, state.PinnedNode) {
		w.writeLog("[PIN] %s больше не ведёт на закреплённый сервер — выбираю заново", state.PinnedTag)
		if state.PinManual && w.keepManualPick(state) {
			return
		}
		tag, err := w.pinBest(rt, top)
		if err != nil {
			w.writeLog("[PIN] Не удалось перезакрепить: %v", err)
			return
		}
		w.writeLog("[PIN] Трафик закреплён за нодой %s", tag)
		return
	}

	if !state.PinManual && w.leaveAvoidedExit(rt, top, state.PinnedTag) {
		return
	}

	restored, err := xkeen.EnsurePinned(rt, w.config.XrayAPIAddr, top, state.PinnedTag)
	if err != nil {
		w.writeLog("[PIN] Не удалось проверить закрепление: %v", err)
		return
	}
	if restored {
		w.writeLog("[PIN] Закрепление восстановлено после перезапуска ядра: %s", state.PinnedTag)
		w.publishPool()
	}
}

// restorePin re-applies a pin the core lost in a restart; a pin that no longer means its node is left to superviseP.
func (w *Watchdog) restorePin() bool {
	if w.poolStore == nil {
		return false
	}
	top := w.detector.Topology()
	state := w.poolStore.Get()
	if top.Mode != xkeen.TopologyPool || state.PinnedTag == "" ||
		xkeen.PinDrifted(w.config.OutboundsFile, top.Selector(), state.PinnedTag, state.PinnedNode) {
		return false
	}

	restored, err := xkeen.EnsurePinned(w.detector.Runtime(), w.config.XrayAPIAddr, top, state.PinnedTag)
	if err != nil {
		return false
	}
	if restored {
		w.writeLog("[PIN] Закрепление восстановлено после перезапуска ядра: %s", state.PinnedTag)
		w.publishPool()
	}
	return true
}

// CoreReturned follows a restart the panel did not run itself, such as XKeen updating: once the core's API answers, the pin goes back and a check runs.
func (w *Watchdog) CoreReturned() {
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		rt, top := w.detector.Runtime(), w.detector.Topology()
		if top.Mode != xkeen.TopologyPool {
			if xkeen.IsRunning(rt.Core) {
				break
			}
		} else if xkeen.BalancerAPIAvailable(rt, w.config.XrayAPIAddr, top.BalancerTag) {
			break
		}
		time.Sleep(2 * time.Second)
	}
	w.CheckNow()
}

// keepManualPick follows a hand-picked server out of the pool: a refresh that
// reshuffles the fastest nodes is no reason to drop the owner's choice.
func (w *Watchdog) keepManualPick(state xkeen.PoolState) bool {
	if server, ok := xkeen.ServerForNode(w.subscription.GetServers(), state.PinnedNode); ok {
		_, err := w.PinServer(server, true, state.PinNote)
		if err == nil {
			return true
		}
		w.writeLog("[PIN] Не удалось сохранить ручной выбор %s: %v", server.Name, err)
	} else if w.replaceManualPick(state) {
		return true
	}

	w.dropManual("выбранного вручную сервера больше нет в подписке, а замены в той же стране нет")
	return false
}

// rotateExit condemns the current node and pins the next best one. A manual
// pick is replaced from its own country first; the pool takes over only when
// that country has nothing live left.
func (w *Watchdog) rotateExit(rt xkeen.Runtime, top xkeen.Topology) {
	if w.poolStore == nil {
		return
	}

	state := w.poolStore.Get()
	if state.PinManual {
		if w.replaceManualPick(state) {
			w.mu.Lock()
			w.lastRotation = time.Now()
			w.mu.Unlock()
			return
		}
		w.dropManual(fmt.Sprintf("выбранный вручную сервер (%s) перестал работать, а замены в той же стране нет", state.PinnedTag))
	}

	if current := state.PinnedTag; current != "" {
		w.condemn(current)
	}

	tag, err := w.pinBest(rt, top)
	if err != nil {
		w.writeLog("[HEALTH] Не удалось сменить ноду: %v", err)
		return
	}

	// The fastest ping proves nothing about traffic, and finding that out one failed check at a time costs minutes per node
	proxy := w.proxyURL()
	for attempt := 1; proxy != nil && attempt < rotateAttempts; attempt++ {
		if _, err := fetchLatency(w.config.CheckURL, proxy, 10*time.Second); err == nil {
			break
		}
		w.writeLog("[HEALTH] Через %s проверка не проходит — пробую следующую ноду", tag)
		w.condemn(tag)
		next, err := w.pinBest(rt, top)
		if err != nil {
			break
		}
		tag = next
	}

	w.mu.Lock()
	w.lastRotation = time.Now()
	w.mu.Unlock()

	w.health.Reset()
	w.writeLog("[HEALTH] Выход переключён на %s", tag)
}

func (w *Watchdog) condemn(tag string) {
	ttl := time.Duration(w.config.BlacklistTTLSec) * time.Second
	if ttl <= 0 {
		ttl = 30 * time.Minute
	}
	w.mu.Lock()
	w.badNodes[tag] = time.Now().Add(ttl)
	w.mu.Unlock()
}

// pinBest picks the fastest node that is not currently condemned and pins it.
func (w *Watchdog) pinBest(rt xkeen.Runtime, top xkeen.Topology) (string, error) {
	tag, err := xkeen.PinBestNode(rt, w.config.XrayAPIAddr, w.config.OutboundsFile, top,
		w.subscription.GetServers(), w.excludedNodes(),
		time.Duration(w.config.ProbeTimeoutMs)*time.Millisecond, w.config.ProbeConcurrency)
	if err != nil {
		return "", err
	}

	if w.poolStore != nil {
		node := xkeen.NodeKeyForTag(w.config.OutboundsFile, top.Selector(), tag)
		if err := w.poolStore.SetPinned(tag, node, false); err != nil {
			w.writeLog("[PIN] Не удалось сохранить закрепление: %v", err)
		}
	}
	w.publishPool()

	return tag, nil
}

func (w *Watchdog) PinBest() (string, error) {
	top := w.detector.Topology()
	if top.Mode != xkeen.TopologyPool {
		return "", fmt.Errorf("пул не включён")
	}
	return w.pinBest(w.detector.Runtime(), top)
}

func (w *Watchdog) dropManual(reason string) {
	w.writeLog("[PIN] Ручной выбор снят: %s — ноду снова выбирает панель", reason)
	if err := w.poolStore.DropManual(reason); err != nil {
		w.writeLog("[PIN] Не удалось сохранить режим: %v", err)
	}
}

// Verdicts and condemnation earned by the previous exit must not count against a node picked by hand.
func (w *Watchdog) NodePinned(tag string) {
	w.mu.Lock()
	delete(w.badNodes, tag)
	w.mu.Unlock()

	w.health.Reset()
	w.publishPool()
}

func (w *Watchdog) ExcludedNodes() map[string]time.Time {
	w.mu.Lock()
	defer w.mu.Unlock()

	excluded := make(map[string]time.Time, len(w.badNodes))
	for tag, until := range w.badNodes {
		if time.Now().Before(until) {
			excluded[tag] = until
		}
	}
	return excluded
}

func (w *Watchdog) publishPool() {
	if w.eventBus != nil {
		w.eventBus.Publish(sse.Event{Type: "pool", Data: struct{}{}})
	}
}

// excludedNodes lists pool tags auto-pick must skip: those serving their condemnation, those exiting from an avoided country and those the last exit scan got nothing through.
func (w *Watchdog) excludedNodes() map[string]bool {
	avoided := w.AvoidedExits()
	failing := w.failingExits()

	w.mu.Lock()
	defer w.mu.Unlock()

	excluded := make(map[string]bool, len(w.badNodes)+len(avoided))
	for tag, until := range w.badNodes {
		if time.Now().After(until) {
			delete(w.badNodes, tag)
			continue
		}
		excluded[tag] = true
	}
	for tag := range avoided {
		excluded[tag] = true
	}
	for _, tag := range failing {
		excluded[tag] = true
	}

	return excluded
}

// handleFailover reacts to a failed or slow proxy. dead means checks through the
// proxy fail while the router's own link works — the exit node itself is down.
func (w *Watchdog) handleFailover(reason string, dead bool) {
	// On Mihomo the proxy-group (url-test/fallback) switches inside the core.
	// There is nothing to rewrite here: the proxy list is synced when the
	// subscription updates, and a restart would only drop connections.
	if rt := w.detector.Runtime(); rt.Core == xkeen.CoreMihomo {
		w.writeLog("[MIHOMO] %s — переключение выполняет proxy-group ядра, конфиг не трогаем", reason)
		return
	}

	// In pool mode the core's balancer (leastPing + observatory) picks the node
	// without a restart. The watchdog owns pool membership, not the choice.
	if top := w.detector.Topology(); top.Mode == xkeen.TopologyPool {
		w.handlePoolFailover(reason, top, dead)
		return
	}

	w.writeLog("[FAILOVER] %s — подбор лучшего сервера...", reason)

	// Remember the failed server BEFORE refreshing: if it disappears from the
	// subscription, GetActiveServer returns servers[0] and the wrong one would
	// be blacklisted.
	prevURI := ""
	if prev := w.subscription.GetActiveServer(); prev != nil {
		prevURI = prev.RawURI
	}

	// Refresh the subscription (the active server is matched by RawURI)
	if _, err := w.subscription.Refresh(); err != nil {
		w.writeLog("[WARN] Не удалось обновить подписку: %v", err)
	}

	server, err := w.selectBest()
	if err != nil {
		w.writeLog("[FAILOVER] %v — переключение не выполнено", err)
		return
	}

	// Hold the failed server out for the TTL so failover does not loop
	w.blacklistServer(prevURI)

	w.writeLog("[FAILOVER] Выбран сервер: %s (%s:%d, %dms)", server.Name, server.Address, server.Port, server.Latency)

	rt := w.detector.Runtime()
	if err := xkeen.ApplyServer(rt, w.config.OutboundsFile, server); err != nil {
		w.writeLog("[ERROR] Конфиг не применён: %v", err)
		return
	}

	if output, err := xkeen.Restart(rt.Dispatcher); err != nil {
		w.writeLog("[ERROR] Ошибка перезапуска: %v (%s)", err, output)
		return
	}

	w.mu.Lock()
	w.failCount = 0
	w.latencyHigh = 0
	w.mu.Unlock()

	w.writeLog("[FAILOVER] Перезапуск выполнен, ожидание следующей проверки")
}

// handlePoolFailover refreshes the subscription and brings pool membership in
// line with it, restarting only when the pool actually drifted. A dead exit is
// then replaced: the pin overrides the balancer, so leastPing never leaves a
// pinned node on its own, however dead it is.
func (w *Watchdog) handlePoolFailover(reason string, top xkeen.Topology, dead bool) {
	w.writeLog("[POOL] %s — проверяю состав пула", reason)

	if _, err := w.subscription.Refresh(); err != nil {
		w.writeLog("[WARN] Не удалось обновить подписку: %v", err)
	}

	servers := w.subscription.GetServers()
	// The stored state names the api file, without which a refresh restarts the core instead of swapping nodes live
	state := xkeen.PoolState{}
	if w.poolStore != nil {
		state = w.poolStore.Get()
	}
	state.BalancerTag, state.Selector = top.BalancerTag, top.Selector()

	result, err := xkeen.RefreshPool(w.detector.Runtime(), w.config.OutboundsFile, w.config.XrayAPIAddr, servers, state,
		xkeen.PoolSelectionFromConfig(w.config, w.geoip, w.exits, w.members))
	switch {
	case err != nil:
		w.writeLog("[ERROR] Пул не синхронизирован: %v", err)
	case result.Changed:
		w.detector.InvalidateTopology()
		how := "с перезапуском ядра"
		if result.Live {
			how = "без перезапуска"
		}
		w.writeLog("[POOL] Пул приведён к подписке: +%d, -%d, заменено %d (%s)", len(result.Added), len(result.Removed), len(result.Replaced), how)
	default:
		w.writeLog("[POOL] Пул совпадает с подпиской — конфиг не трогаем")
	}

	w.mu.Lock()
	w.failCount = 0
	w.latencyHigh = 0
	w.mu.Unlock()

	if dead && w.poolStore != nil {
		w.rotateExit(w.detector.Runtime(), w.detector.Topology())
	}
}

// selectBest picks the lowest-latency live server, skipping the current one,
// blacklisted ones, non-VLESS entries and servers in avoided countries.
func (w *Watchdog) selectBest() (*models.Server, error) {
	data := w.subscription.GetData()
	if len(data.Servers) == 0 {
		return nil, fmt.Errorf("нет доступных серверов")
	}
	currentID := data.ActiveID

	var candidates []models.Server
	skippedGeo := 0
	for _, s := range data.Servers {
		if s.ID == currentID {
			continue
		}
		if w.isBlacklisted(s.RawURI) {
			continue
		}
		if s.Protocol != "" && s.Protocol != "vless" {
			continue
		}
		if s.ExcludeFromPool {
			continue
		}
		if !w.isServerAllowed(s) {
			skippedGeo++
			continue
		}
		candidates = append(candidates, s)
	}

	if skippedGeo > 0 {
		w.writeLog("[GEO] Пропущено %d сервер(ов) из заблокированных стран / нераспознанных", skippedGeo)
	}

	if len(candidates) == 0 {
		return nil, fmt.Errorf("нет разрешённых серверов для авто-переключения")
	}

	timeout := time.Duration(w.config.ProbeTimeoutMs) * time.Millisecond
	checked := xkeen.CheckAllLatencies(candidates, timeout, w.config.ProbeConcurrency)
	w.subscription.UpdateLatencies(checked)

	best := -1
	bestLat := int(^uint(0) >> 1)
	for i := range checked {
		if checked[i].Latency >= 0 && checked[i].Latency < bestLat {
			bestLat = checked[i].Latency
			best = i
		}
	}
	if best < 0 {
		return nil, fmt.Errorf("ни один разрешённый сервер не ответил")
	}

	// By RawURI, not index: a Refresh may have run between snapshot and activation
	return w.subscription.SetActiveByRawURI(checked[best].RawURI)
}

// AllowedActiveOrBest returns the server whose outbound to apply after an
// automatic subscription refresh. If the active one ended up in an avoided
// country (the refresh may have replaced it with an RU/BY servers[0]), it picks
// an allowed replacement. With no replacement it keeps the current one —
// connectivity wins — and logs that.
func (w *Watchdog) AllowedActiveOrBest() *models.Server {
	active := w.subscription.GetActiveServer()
	if active == nil {
		return nil
	}
	if w.isServerAllowed(*active) {
		return active
	}

	w.writeLog("[AUTO-UPDATE] активный сервер в избегаемой стране — подбор замены")
	best, err := w.selectBest()
	if err != nil {
		w.writeLog("[AUTO-UPDATE] разрешённой замены нет (%v) — оставляю текущий", err)
		return active
	}
	return best
}

// isServerAllowed decides whether automatic switching may use a server. GeoIP is
// the primary signal (it proves the server is not in a blocked country); the
// name is the fallback.
func (w *Watchdog) isServerAllowed(s models.Server) bool {
	// Manual override or name-derived country: an avoided one is an immediate no
	effCountry := xkeen.ServerCountry(s)
	if effCountry != "" && w.isAvoidedCountry(effCountry) {
		return false
	}

	// GeoIP is the authoritative check, against the real IP
	if w.geoip != nil {
		avoidCC, resolved := w.geoip.Inspect(s.Address)
		if resolved {
			return avoidCC == "" // resolves and is not in an avoided country
		}
		// does not resolve, fall through to the name check
	}

	// Fallback (no GeoIP, or it did not resolve): strict mode — allow only when
	// the name yields a known, permitted country
	return effCountry != ""
}

func (w *Watchdog) isAvoidedCountry(cc string) bool {
	cc = strings.ToUpper(cc)
	for _, a := range w.config.AvoidCountries() {
		if strings.ToUpper(strings.TrimSpace(a)) == cc {
			return true
		}
	}
	return false
}

func (w *Watchdog) blacklistServer(uri string) {
	ttl := time.Duration(w.config.BlacklistTTLSec) * time.Second
	if ttl <= 0 || uri == "" {
		return
	}
	w.mu.Lock()
	w.blacklist[uri] = time.Now().Add(ttl)
	w.mu.Unlock()
}

func (w *Watchdog) isBlacklisted(uri string) bool {
	if uri == "" {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	until, ok := w.blacklist[uri]
	if !ok {
		return false
	}
	if time.Now().After(until) {
		delete(w.blacklist, uri)
		return false
	}
	return true
}

// ClearBlacklist drops a server from the blacklist, e.g. on a manual pick.
func (w *Watchdog) ClearBlacklist(uri string) {
	if uri == "" {
		return
	}
	w.mu.Lock()
	delete(w.blacklist, uri)
	w.mu.Unlock()
}

// rotateLog truncates the log on startup once it exceeds maxBytes, keeping the
// last keepBytes from a line boundary — a router log must not grow forever.
func rotateLog(path string, maxBytes, keepBytes int64) {
	st, err := os.Stat(path)
	if err != nil || st.Size() <= maxBytes {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	if int64(len(data)) > keepBytes {
		data = data[int64(len(data))-keepBytes:]
		if idx := bytes.IndexByte(data, '\n'); idx >= 0 && idx+1 <= len(data) {
			data = data[idx+1:]
		}
	}
	os.WriteFile(path, data, 0644)
}

func (w *Watchdog) writeLog(format string, args ...interface{}) {
	timestamp := time.Now().Format("2006-01-02 15:04:05")
	msg := fmt.Sprintf("%s %s", timestamp, fmt.Sprintf(format, args...))

	log.Println(msg)

	w.mu.Lock()
	w.logs = append(w.logs, msg)
	// Keep at most 500 lines in memory
	if len(w.logs) > 500 {
		w.logs = w.logs[len(w.logs)-500:]
	}
	w.mu.Unlock()

	if w.logFile != nil {
		w.logFile.WriteString(msg + "\n")
	}

	if w.eventBus != nil {
		w.eventBus.Publish(sse.Event{Type: "log", Data: msg})
	}
}

// Log writes a line to the panel log and the UI stream. Exported so that pool
// events raised outside the watchdog land in the same place: they used to go to
// stdout, which the init script discards, leaving nothing to debug with.
func (w *Watchdog) Log(format string, args ...interface{}) {
	w.writeLog(format, args...)
}

// GetStatus returns the current status.
func (w *Watchdog) GetStatus() models.Status {
	w.mu.RLock()
	defer w.mu.RUnlock()

	rt := w.detector.Runtime()

	restarting := xkeen.IsRestarting()
	coreRunning := xkeen.IsRunning(rt.Core)

	// During a restart the core's state is unreliable — the process may still be
	// alive or already killed — so "connected" is withheld rather than guessed
	if restarting {
		coreRunning = false
	}

	status := models.Status{
		Connected:      w.connected && !restarting,
		Internet:       w.internet,
		ProxyChecked:   w.proxyChecked,
		XrayRunning:    coreRunning,
		Restarting:     restarting,
		Latency:        w.lastLatency,
		LastCheck:      w.lastCheck,
		WatchdogActive: w.active,
		PanelVersion:   version.Version,
		Core:           rt.Core,
		Mode:           rt.Mode,
		XKeenVersion:   rt.Version,
		Generation:     rt.Generation,
	}

	// Uptime
	if w.connected {
		uptime := time.Since(w.startTime)
		hours := int(uptime.Hours())
		minutes := int(uptime.Minutes()) % 60
		if hours > 0 {
			status.Uptime = fmt.Sprintf("%dh %dm", hours, minutes)
		} else {
			status.Uptime = fmt.Sprintf("%dm", minutes)
		}
	}

	// In pool mode traffic goes through the pinned node, not the subscription's active entry
	if server := w.currentServer(); server != nil {
		status.CurrentServer = server.Name
		status.Protocol = server.Protocol
	}

	return status
}

func (w *Watchdog) currentServer() *models.Server {
	if w.poolStore != nil && w.detector.Topology().Mode == xkeen.TopologyPool {
		state := w.poolStore.Get()
		if server, ok := xkeen.ServerForNode(w.subscription.GetServers(), state.PinnedNode); ok {
			return &server
		}
		if state.PinnedTag != "" {
			return &models.Server{Name: state.PinnedTag, Protocol: "vless"}
		}
	}
	return w.subscription.GetActiveServer()
}

// GetLogs returns the last n log lines.
func (w *Watchdog) GetLogs(n int) []string {
	w.mu.RLock()
	defer w.mu.RUnlock()

	if n <= 0 || n > len(w.logs) {
		n = len(w.logs)
	}

	// Fall back to the file when the in-memory log is shorter
	if n > len(w.logs) && w.config.LogFile != "" {
		return w.readLogFile(n)
	}

	result := make([]string, n)
	copy(result, w.logs[len(w.logs)-n:])
	return result
}

func (w *Watchdog) readLogFile(n int) []string {
	data, err := os.ReadFile(w.config.LogFile)
	if err != nil {
		return w.logs
	}

	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if n > len(lines) {
		n = len(lines)
	}
	return lines[len(lines)-n:]
}

// SetActive turns the watchdog on or off.
func (w *Watchdog) SetActive(active bool) {
	w.mu.Lock()
	w.active = active
	w.mu.Unlock()

	if active {
		w.writeLog("Watchdog включён")
	} else {
		w.writeLog("Watchdog выключен")
	}

	w.publishStatus()
}

// CheckNow asks for a check without waiting for the next tick, on the loop's own goroutine.
func (w *Watchdog) CheckNow() {
	select {
	case w.trigger <- struct{}{}:
	default:
	}
}

// IsActive reports whether the watchdog is running.
func (w *Watchdog) IsActive() bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.active
}
