package xkeen

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"xkeen-panel/internal/models"
)

type SubscriptionManager struct {
	dataDir string
	data    *models.SubscriptionData
	mu      sync.RWMutex
}

func NewSubscriptionManager(dataDir string) *SubscriptionManager {
	return &SubscriptionManager{
		dataDir: dataDir,
		data:    &models.SubscriptionData{},
	}
}

func (sm *SubscriptionManager) filePath() string {
	return filepath.Join(sm.dataDir, "subscription.json")
}

// Load reads the stored subscription and migrates legacy single-URL files into Subscriptions.
func (sm *SubscriptionManager) Load() error {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	data, err := os.ReadFile(sm.filePath())
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}

	if err := json.Unmarshal(data, sm.data); err != nil {
		return err
	}
	sm.ensureSubsLocked()
	sm.syncServerMetaLocked()
	return nil
}

// Save writes the subscription to disk.
func (sm *SubscriptionManager) Save() error {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	return sm.saveLocked()
}

func (sm *SubscriptionManager) saveLocked() error {
	if err := os.MkdirAll(sm.dataDir, 0700); err != nil {
		return err
	}

	data, err := json.MarshalIndent(sm.data, "", "  ")
	if err != nil {
		return err
	}

	return os.WriteFile(sm.filePath(), data, 0600)
}

// ensureSubsLocked migrates a legacy single-URL SubscriptionData into a 1-item Subscriptions slice.
func (sm *SubscriptionManager) ensureSubsLocked() {
	if len(sm.data.Subscriptions) == 0 && strings.TrimSpace(sm.data.URL) != "" {
		name := defaultSubName("", sm.data.URL)
		sm.data.Subscriptions = []models.Subscription{{
			ID:          "sub-1",
			Name:        name,
			URL:         sm.data.URL,
			UseInPool:   true,
			LastUpdated: sm.data.LastUpdated,
			ServerCount: len(sm.data.Servers),
		}}
		for i := range sm.data.Servers {
			if sm.data.Servers[i].SubscriptionID == "" {
				sm.data.Servers[i].SubscriptionID = "sub-1"
				sm.data.Servers[i].SubscriptionName = name
			}
		}
	}
	if len(sm.data.Subscriptions) > 0 {
		sm.data.URL = sm.data.Subscriptions[0].URL
	}
}

func (sm *SubscriptionManager) syncServerMetaLocked() {
	byID := make(map[string]models.Subscription, len(sm.data.Subscriptions))
	for _, sub := range sm.data.Subscriptions {
		byID[sub.ID] = sub
	}
	for i := range sm.data.Servers {
		if sub, ok := byID[sm.data.Servers[i].SubscriptionID]; ok {
			sm.data.Servers[i].SubscriptionName = sub.Name
			sm.data.Servers[i].ExcludeFromPool = !sub.UseInPool
		}
	}
}

func (sm *SubscriptionManager) nextSubIDLocked() string {
	used := make(map[string]bool, len(sm.data.Subscriptions))
	for _, s := range sm.data.Subscriptions {
		used[s.ID] = true
	}
	for i := 1; ; i++ {
		id := "sub-" + strconv.Itoa(i)
		if !used[id] {
			return id
		}
	}
}

// UpdateURL sets the primary subscription URL, then downloads and parses it.
// Kept for backward compatibility with the first-run wizard and single-sub callers.
func (sm *SubscriptionManager) UpdateURL(rawURL string) ([]models.Server, error) {
	rawURL = strings.TrimSpace(rawURL)
	servers, title, err := sm.downloadAndParse(rawURL)
	if err != nil {
		return nil, err
	}

	sm.mu.Lock()
	sm.ensureSubsLocked()
	now := time.Now()

	if len(sm.data.Subscriptions) <= 1 {
		id := "sub-1"
		useInPool := true
		name := defaultSubName(title, rawURL)
		if len(sm.data.Subscriptions) == 1 {
			id = sm.data.Subscriptions[0].ID
			useInPool = sm.data.Subscriptions[0].UseInPool
		}
		sub := models.Subscription{
			ID:          id,
			Name:        name,
			URL:         rawURL,
			UseInPool:   useInPool,
			LastUpdated: now,
			ServerCount: len(servers),
		}
		sm.data.Subscriptions = []models.Subscription{sub}
		sm.data.URL = rawURL
		tagServers(servers, sub)
		sm.applyRefreshLocked(servers)
		err = sm.saveLocked()
		out := append([]models.Server(nil), sm.data.Servers...)
		sm.mu.Unlock()
		return out, err
	}

	// Multiple subscriptions exist: replace the first one and keep the rest.
	sub := sm.data.Subscriptions[0]
	sub.URL = rawURL
	if sub.Name == "" {
		sub.Name = defaultSubName(title, rawURL)
	}
	sub.LastUpdated = now
	sub.LastError = ""
	sub.ServerCount = len(servers)
	sm.data.Subscriptions[0] = sub
	sm.data.URL = rawURL

	tagServers(servers, sub)
	merged := sm.rebuildServersLocked(map[string][]models.Server{sub.ID: servers})
	sm.applyRefreshLocked(merged)
	err = sm.saveLocked()
	out := append([]models.Server(nil), sm.data.Servers...)
	sm.mu.Unlock()
	return out, err
}

// AddSubscription adds a new subscription source, downloads its servers, and merges them.
func (sm *SubscriptionManager) AddSubscription(name, rawURL string, useInPool bool) (models.Subscription, []models.Server, error) {
	rawURL = strings.TrimSpace(rawURL)
	name = strings.TrimSpace(name)
	if rawURL == "" {
		return models.Subscription{}, nil, fmt.Errorf("URL обязателен")
	}

	sm.mu.RLock()
	for _, existing := range sm.data.Subscriptions {
		if existing.URL == rawURL {
			sm.mu.RUnlock()
			return models.Subscription{}, nil, fmt.Errorf("эта ссылка подписки уже добавлена")
		}
	}
	if len(sm.data.Subscriptions) == 0 && sm.data.URL == rawURL {
		sm.mu.RUnlock()
		return models.Subscription{}, nil, fmt.Errorf("эта ссылка подписки уже добавлена")
	}
	sm.mu.RUnlock()

	fetched, title, err := sm.downloadAndParse(rawURL)
	if err != nil {
		return models.Subscription{}, nil, err
	}

	sm.mu.Lock()
	sm.ensureSubsLocked()
	for _, existing := range sm.data.Subscriptions {
		if existing.URL == rawURL {
			sm.mu.Unlock()
			return models.Subscription{}, nil, fmt.Errorf("эта ссылка подписки уже добавлена")
		}
	}

	if name == "" {
		name = defaultSubName(title, rawURL)
	}
	sub := models.Subscription{
		ID:          sm.nextSubIDLocked(),
		Name:        name,
		URL:         rawURL,
		UseInPool:   useInPool,
		LastUpdated: time.Now(),
		ServerCount: len(fetched),
	}
	sm.data.Subscriptions = append(sm.data.Subscriptions, sub)
	if sm.data.URL == "" {
		sm.data.URL = rawURL
	}

	tagServers(fetched, sub)
	merged := sm.rebuildServersLocked(map[string][]models.Server{sub.ID: fetched})
	sm.applyRefreshLocked(merged)
	err = sm.saveLocked()
	out := append([]models.Server(nil), sm.data.Servers...)
	sm.mu.Unlock()

	return sub, out, err
}

// UpdateSubscription modifies a subscription's name, URL, or pool participation.
func (sm *SubscriptionManager) UpdateSubscription(id string, name *string, newURL *string, useInPool *bool) (models.Subscription, []models.Server, error) {
	sm.mu.RLock()
	var current *models.Subscription
	for i := range sm.data.Subscriptions {
		if sm.data.Subscriptions[i].ID == id {
			c := sm.data.Subscriptions[i]
			current = &c
			break
		}
	}
	if current == nil && len(sm.data.Subscriptions) == 0 && sm.data.URL != "" && id == "sub-1" {
		c := models.Subscription{
			ID:        "sub-1",
			Name:      defaultSubName("", sm.data.URL),
			URL:       sm.data.URL,
			UseInPool: true,
		}
		current = &c
	}
	sm.mu.RUnlock()

	if current == nil {
		return models.Subscription{}, nil, fmt.Errorf("подписка %q не найдена", id)
	}

	var fetched []models.Server
	var title string
	urlChanged := false
	targetURL := current.URL
	if newURL != nil {
		trimmed := strings.TrimSpace(*newURL)
		if trimmed == "" {
			return models.Subscription{}, nil, fmt.Errorf("URL обязателен")
		}
		if trimmed != current.URL {
			urlChanged = true
			targetURL = trimmed
			var err error
			fetched, title, err = sm.downloadAndParse(targetURL)
			if err != nil {
				return models.Subscription{}, nil, err
			}
		}
	}

	sm.mu.Lock()
	sm.ensureSubsLocked()

	idx := -1
	for i := range sm.data.Subscriptions {
		if sm.data.Subscriptions[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		sm.mu.Unlock()
		return models.Subscription{}, nil, fmt.Errorf("подписка %q не найдена", id)
	}
	if urlChanged {
		for i, s := range sm.data.Subscriptions {
			if i != idx && s.URL == targetURL {
				sm.mu.Unlock()
				return models.Subscription{}, nil, fmt.Errorf("эта ссылка подписки уже добавлена")
			}
		}
	}

	sub := sm.data.Subscriptions[idx]
	if name != nil {
		trimmed := strings.TrimSpace(*name)
		if trimmed != "" {
			sub.Name = trimmed
		} else {
			sub.Name = defaultSubName(title, targetURL)
		}
	}
	if useInPool != nil {
		sub.UseInPool = *useInPool
	}
	if urlChanged {
		sub.URL = targetURL
		sub.LastUpdated = time.Now()
		sub.LastError = ""
		sub.ServerCount = len(fetched)
	}
	sm.data.Subscriptions[idx] = sub
	sm.data.URL = sm.data.Subscriptions[0].URL

	replacements := map[string][]models.Server{}
	if urlChanged {
		tagServers(fetched, sub)
		replacements[sub.ID] = fetched
	}
	merged := sm.rebuildServersLocked(replacements)
	sm.applyRefreshLocked(merged)
	err := sm.saveLocked()
	out := append([]models.Server(nil), sm.data.Servers...)
	sm.mu.Unlock()

	return sub, out, err
}

// RemoveSubscription deletes a subscription and all of its servers.
func (sm *SubscriptionManager) RemoveSubscription(id string) ([]models.Server, error) {
	sm.mu.Lock()
	sm.ensureSubsLocked()

	idx := -1
	for i := range sm.data.Subscriptions {
		if sm.data.Subscriptions[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		sm.mu.Unlock()
		return nil, fmt.Errorf("подписка %q не найдена", id)
	}

	sm.data.Subscriptions = append(sm.data.Subscriptions[:idx], sm.data.Subscriptions[idx+1:]...)
	if len(sm.data.Subscriptions) > 0 {
		sm.data.URL = sm.data.Subscriptions[0].URL
	} else {
		sm.data.URL = ""
	}

	merged := sm.rebuildServersLocked(nil)
	sm.applyRefreshLocked(merged)
	err := sm.saveLocked()
	out := append([]models.Server(nil), sm.data.Servers...)
	sm.mu.Unlock()

	return out, err
}

// Refresh reloads servers from every configured subscription. If one provider fails
// while others succeed, its previously cached servers are kept and its LastError is recorded.
func (sm *SubscriptionManager) Refresh() ([]models.Server, error) {
	sm.mu.Lock()
	sm.ensureSubsLocked()
	subs := append([]models.Subscription(nil), sm.data.Subscriptions...)
	sm.mu.Unlock()

	if len(subs) == 0 {
		return nil, fmt.Errorf("URL подписки не задан")
	}

	type fetchResult struct {
		servers []models.Server
		title   string
		err     error
	}
	results := make(map[string]fetchResult, len(subs))
	succeeded := 0
	var lastErr error
	for _, sub := range subs {
		servers, title, err := sm.downloadAndParse(sub.URL)
		results[sub.ID] = fetchResult{servers: servers, title: title, err: err}
		if err != nil {
			lastErr = err
		} else {
			succeeded++
		}
	}

	sm.mu.Lock()
	sm.ensureSubsLocked()
	now := time.Now()
	replacements := make(map[string][]models.Server, succeeded)
	for i := range sm.data.Subscriptions {
		sub := sm.data.Subscriptions[i]
		res, ok := results[sub.ID]
		if !ok {
			continue
		}
		if res.err != nil {
			sub.LastError = res.err.Error()
		} else {
			sub.LastUpdated = now
			sub.LastError = ""
			sub.ServerCount = len(res.servers)
			if sub.Name == "" {
				sub.Name = defaultSubName(res.title, sub.URL)
			}
			tagServers(res.servers, sub)
			replacements[sub.ID] = res.servers
		}
		sm.data.Subscriptions[i] = sub
	}

	if succeeded == 0 {
		_ = sm.saveLocked()
		sm.mu.Unlock()
		return nil, lastErr
	}

	merged := sm.rebuildServersLocked(replacements)
	sm.applyRefreshLocked(merged)
	err := sm.saveLocked()
	out := append([]models.Server(nil), sm.data.Servers...)
	sm.mu.Unlock()

	return out, err
}

// rebuildServersLocked combines servers across all current subscriptions in subscription order,
// substituting any newly fetched slices from replacements and refreshing metadata on cached ones.
func (sm *SubscriptionManager) rebuildServersLocked(replacements map[string][]models.Server) []models.Server {
	bySub := make(map[string][]models.Server, len(sm.data.Subscriptions))
	for _, srv := range sm.data.Servers {
		bySub[srv.SubscriptionID] = append(bySub[srv.SubscriptionID], srv)
	}

	var merged []models.Server
	for i := range sm.data.Subscriptions {
		sub := sm.data.Subscriptions[i]
		var list []models.Server
		if fresh, ok := replacements[sub.ID]; ok {
			list = fresh
		} else {
			list = bySub[sub.ID]
		}
		tagServers(list, sub)
		sm.data.Subscriptions[i].ServerCount = len(list)
		merged = append(merged, list...)
	}

	for i := range merged {
		merged[i].ID = i
	}
	return merged
}

func tagServers(servers []models.Server, sub models.Subscription) {
	for i := range servers {
		servers[i].SubscriptionID = sub.ID
		servers[i].SubscriptionName = sub.Name
		servers[i].ExcludeFromPool = !sub.UseInPool
	}
}

// applyRefreshLocked swaps the server list, keeping the active server matched by
// RawURI rather than index and carrying manual country overrides across. Call
// with sm.mu held.
func (sm *SubscriptionManager) applyRefreshLocked(servers []models.Server) {
	var activeURI string
	if sm.data.ActiveID >= 0 && sm.data.ActiveID < len(sm.data.Servers) {
		activeURI = sm.data.Servers[sm.data.ActiveID].RawURI
	}

	carryOverrides(sm.data.Servers, servers)

	for i := range servers {
		servers[i].ID = i
	}

	sm.data.LastUpdated = time.Now()
	sm.data.Servers = servers

	newActive := 0
	if activeURI != "" {
		for i := range servers {
			if servers[i].RawURI == activeURI {
				newActive = i
				break
			}
		}
	}
	sm.data.ActiveID = newActive
	for i := range sm.data.Servers {
		sm.data.Servers[i].Active = i == newActive
	}
}

// carryOverrides moves what the panel knows about a server onto the new list by RawURI: the manual country and the last measured latency, which a refresh would otherwise blank every time.
func carryOverrides(old, fresh []models.Server) {
	if len(old) == 0 {
		return
	}
	known := make(map[string]models.Server, len(old))
	for _, server := range old {
		if server.RawURI != "" {
			known[server.RawURI] = server
		}
	}
	for i := range fresh {
		if prev, ok := known[fresh[i].RawURI]; ok {
			fresh[i].CountryOverride = prev.CountryOverride
			fresh[i].Latency = prev.Latency
			fresh[i].LastChecked = prev.LastChecked
		}
	}
}

// GetData returns a copy of the subscription. Servers and Subscriptions are deep-copied:
// otherwise the caller would read the live slice unlocked, racing SetActive and friends.
func (sm *SubscriptionManager) GetData() models.SubscriptionData {
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	d := *sm.data
	d.Servers = append([]models.Server(nil), sm.data.Servers...)
	d.Subscriptions = append([]models.Subscription(nil), sm.data.Subscriptions...)
	if len(d.Subscriptions) == 0 && strings.TrimSpace(d.URL) != "" {
		name := defaultSubName("", d.URL)
		d.Subscriptions = []models.Subscription{{
			ID:          "sub-1",
			Name:        name,
			URL:         d.URL,
			UseInPool:   true,
			LastUpdated: d.LastUpdated,
			ServerCount: len(d.Servers),
		}}
		for i := range d.Servers {
			if d.Servers[i].SubscriptionID == "" {
				d.Servers[i].SubscriptionID = "sub-1"
				d.Servers[i].SubscriptionName = name
			}
		}
	}
	return d
}

// GetServers returns the server list.
func (sm *SubscriptionManager) GetServers() []models.Server {
	sm.mu.RLock()
	defer sm.mu.RUnlock()

	result := make([]models.Server, len(sm.data.Servers))
	copy(result, sm.data.Servers)
	return result
}

// UpdateLatencies stores measured latencies back into the subscription by RawURI,
// so the UI shows them at once and does not lose them on refresh.
func (sm *SubscriptionManager) UpdateLatencies(checked []models.Server) {
	sm.mu.Lock()

	byURI := make(map[string]int, len(checked))
	for _, c := range checked {
		if c.RawURI != "" {
			byURI[c.RawURI] = c.Latency
		}
	}

	now := time.Now()
	for i := range sm.data.Servers {
		if lat, ok := byURI[sm.data.Servers[i].RawURI]; ok {
			sm.data.Servers[i].Latency = lat
			sm.data.Servers[i].LastChecked = now
		}
	}

	data, err := json.MarshalIndent(sm.data, "", "  ")
	sm.mu.Unlock()

	if err != nil {
		return
	}
	if err := os.MkdirAll(sm.dataDir, 0700); err == nil {
		os.WriteFile(sm.filePath(), data, 0600)
	}
}

// SetCountryOverride sets a server's country by hand — needed in strict mode when
// detection could not resolve it.
func (sm *SubscriptionManager) SetCountryOverride(id int, country string) error {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	if id < 0 || id >= len(sm.data.Servers) {
		return fmt.Errorf("сервер с id %d не найден", id)
	}

	sm.data.Servers[id].CountryOverride = strings.ToUpper(strings.TrimSpace(country))

	return sm.saveLocked()
}

// SetActive makes the server with the given id active.
func (sm *SubscriptionManager) SetActive(id int) (*models.Server, error) {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	if id < 0 || id >= len(sm.data.Servers) {
		return nil, fmt.Errorf("сервер с id %d не найден", id)
	}

	sm.data.ActiveID = id
	for i := range sm.data.Servers {
		sm.data.Servers[i].Active = i == id
	}

	server := sm.data.Servers[id]
	if err := sm.saveLocked(); err != nil {
		return nil, err
	}

	return &server, nil
}

// SetActiveByRawURI activates a server by its stable RawURI under a single lock.
// Safer than SetActive(id) when a Refresh may have run between snapshot and
// activation: indices move, RawURI does not.
func (sm *SubscriptionManager) SetActiveByRawURI(uri string) (*models.Server, error) {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	idx := -1
	for i := range sm.data.Servers {
		if sm.data.Servers[i].RawURI == uri {
			idx = i
			break
		}
	}
	if idx < 0 {
		return nil, fmt.Errorf("сервер не найден по RawURI")
	}

	sm.data.ActiveID = idx
	for i := range sm.data.Servers {
		sm.data.Servers[i].Active = i == idx
	}
	server := sm.data.Servers[idx]

	if err := sm.saveLocked(); err != nil {
		return nil, err
	}

	return &server, nil
}

// GetActiveServer returns the active server.
func (sm *SubscriptionManager) GetActiveServer() *models.Server {
	sm.mu.RLock()
	defer sm.mu.RUnlock()

	if len(sm.data.Servers) == 0 {
		return nil
	}

	id := sm.data.ActiveID
	if id < 0 || id >= len(sm.data.Servers) {
		return nil
	}

	s := sm.data.Servers[id]
	return &s
}

// SelectNext switches to the next server in the list.
func (sm *SubscriptionManager) SelectNext() (*models.Server, error) {
	sm.mu.RLock()
	count := len(sm.data.Servers)
	current := sm.data.ActiveID
	sm.mu.RUnlock()

	if count == 0 {
		return nil, fmt.Errorf("нет доступных серверов")
	}

	next := (current + 1) % count
	return sm.SetActive(next)
}

func (sm *SubscriptionManager) downloadAndParse(rawURL string) ([]models.Server, string, error) {
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Get(rawURL)
	if err != nil {
		return nil, "", fmt.Errorf("ошибка загрузки подписки: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("сервер вернул код %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", fmt.Errorf("ошибка чтения ответа: %w", err)
	}

	servers, err := ParseSubscription(string(body))
	if err != nil {
		return nil, "", err
	}
	return servers, parseProfileTitle(resp.Header.Get("profile-title")), nil
}

func parseProfileTitle(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(raw), "base64:") {
		enc := strings.TrimSpace(raw[len("base64:"):])
		decoded, err := base64.StdEncoding.DecodeString(enc)
		if err != nil {
			decoded, err = base64.RawStdEncoding.DecodeString(enc)
		}
		if err == nil {
			raw = string(decoded)
		}
	}
	return strings.TrimSpace(raw)
}

func defaultSubName(profileTitle, rawURL string) string {
	if t := strings.TrimSpace(profileTitle); t != "" {
		return t
	}
	if u, err := url.Parse(strings.TrimSpace(rawURL)); err == nil && u.Host != "" {
		return u.Hostname()
	}
	return "Подписка"
}
