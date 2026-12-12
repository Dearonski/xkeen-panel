package xkeen

import (
	"log"
	"sort"
	"strings"
	"time"

	"xkeen-panel/internal/geoip"
	"xkeen-panel/internal/models"
)

// DefaultPoolMaxNodes caps how many subscription servers end up in a pool.
//
// Every node is probed separately by observatory, so a pool built from a large
// subscription turns into constant VLESS handshakes on a router that has better
// things to do. A handful of the closest live nodes is what leastPing needs.
const DefaultPoolMaxNodes = 10

// PoolSelection decides which subscription servers a pool is built from.
type PoolSelection struct {
	MaxNodes         int
	AvoidCountries   []string
	GeoIP            *geoip.Matcher
	ProbeTimeout     time.Duration
	ProbeConcurrency int

	// Keep holds the endpoints already in the pool. They stay in it as long as
	// they answer, so ordinary latency jitter cannot reshuffle membership.
	Keep map[endpoint]bool

	Exits *ExitStore

	// Members are endpoints the owner put into the pool by hand: they take slots first and skip the country filter
	Members map[string]bool
}

// SelectPoolServers filters and ranks the subscription for pool membership:
// VLESS only, no avoided countries, live first, closest first.
//
// The country filter matters because the balancer picks the node — an RU server
// left in the pool is one the balancer may route through, whatever
// auto_switch_avoid_countries says.
func SelectPoolServers(servers []models.Server, sel PoolSelection) []models.Server {
	max := sel.MaxNodes
	if max <= 0 {
		max = DefaultPoolMaxNodes
	}

	allowed := poolCandidates(servers, sel)
	if len(allowed) == 0 {
		return nil
	}
	if len(allowed) <= max && sel.ProbeTimeout <= 0 {
		return allowed
	}

	ranked := sel.rankByLatency(allowed)
	ranked = sel.incumbentsFirst(ranked)
	ranked = sel.cleanExitsFirst(ranked)
	ranked, members := sel.membersFirst(ranked)
	if members > max {
		max = members
	}
	if len(ranked) > max {
		ranked = ranked[:max]
	}

	return ranked
}

func (sel PoolSelection) isMember(server models.Server) bool {
	return len(sel.Members) > 0 && sel.Members[NodeKeyOfServer(server)]
}

// A member stays even when it does not answer: the owner asked for it by name
func (sel PoolSelection) membersFirst(servers []models.Server) ([]models.Server, int) {
	if len(sel.Members) == 0 {
		return servers, 0
	}

	var members, rest []models.Server
	for _, server := range servers {
		if sel.isMember(server) {
			members = append(members, server)
			continue
		}
		rest = append(rest, server)
	}
	return append(members, rest...), len(members)
}

func poolCandidates(servers []models.Server, sel PoolSelection) []models.Server {
	var allowed []models.Server
	for _, server := range servers {
		if server.RawURI == "" || (server.Protocol != "" && server.Protocol != "vless") {
			continue
		}
		if server.ExcludeFromPool && !sel.isMember(server) {
			continue
		}
		if sel.avoided(server) && !sel.isMember(server) {
			continue
		}
		allowed = append(allowed, server)
	}
	return uniqueEndpoints(allowed)
}

// Nodes exiting from an avoided country only fill slots no clean node can, since auto-pick skips them anyway
func (sel PoolSelection) cleanExitsFirst(servers []models.Server) []models.Server {
	if sel.Exits == nil || sel.GeoIP == nil {
		return servers
	}

	var clean, avoided []models.Server
	for _, server := range servers {
		exits, ok := sel.Exits.Get(NodeKeyOfServer(server))
		if _, bad := exits.Avoided(sel.GeoIP); ok && bad {
			avoided = append(avoided, server)
			continue
		}
		clean = append(clean, server)
	}
	return append(clean, avoided...)
}

// Providers list one endpoint under several names (an expiry date, a news channel), which took several pool slots
func uniqueEndpoints(servers []models.Server) []models.Server {
	index := map[endpoint]int{}
	unique := make([]models.Server, 0, len(servers))

	for _, server := range servers {
		ep, ok := endpointOfServer(server)
		if !ok {
			unique = append(unique, server)
			continue
		}
		if i, seen := index[ep]; seen {
			unique[i] = preferNamed(unique[i], server)
			continue
		}
		index[ep] = len(unique)
		unique = append(unique, server)
	}

	return unique
}

// The entry naming a country is the real server; the others are provider notices
func preferNamed(current, candidate models.Server) models.Server {
	if ServerCountry(current) == "" && ServerCountry(candidate) != "" {
		return candidate
	}
	return current
}

func NodeRepresentatives(servers []models.Server) map[string]int {
	reps := map[string]int{}
	for _, server := range uniqueEndpoints(servers) {
		if ep, ok := endpointOfServer(server); ok {
			reps[ep.Key()] = server.ID
		}
	}
	return reps
}

// incumbentsFirst moves servers already in the pool ahead of newcomers, keeping
// each group in latency order.
//
// Ranking purely by latency meant a node could drop out of the pool because a
// measurement wobbled by a few milliseconds. Every such reshuffle rewrote the
// pool, and replacing an outbound in the running core closes the connections it
// carries — long-lived ones like a Telegram session do not survive that.
func (sel PoolSelection) incumbentsFirst(servers []models.Server) []models.Server {
	if len(sel.Keep) == 0 {
		return servers
	}

	var incumbents, newcomers []models.Server
	for _, server := range servers {
		ep, ok := endpointOfServer(server)
		if ok && sel.Keep[ep] && server.Latency >= 0 {
			incumbents = append(incumbents, server)
			continue
		}
		newcomers = append(newcomers, server)
	}

	return append(incumbents, newcomers...)
}

// rankByLatency probes the candidates and puts the responding ones first.
//
// A probe failure is not proof a server is dead — the router's own uplink may be
// down, which is exactly when a pool rebuild happens — so unreachable servers
// are kept as a tail rather than dropped. An empty pool would be worse.
func (sel PoolSelection) rankByLatency(servers []models.Server) []models.Server {
	if sel.ProbeTimeout <= 0 {
		return servers
	}

	checked := CheckAllLatencies(servers, sel.ProbeTimeout, sel.ProbeConcurrency)

	var live, dead []models.Server
	for _, server := range checked {
		if server.Latency >= 0 {
			live = append(live, server)
		} else {
			dead = append(dead, server)
		}
	}

	sort.SliceStable(live, func(i, j int) bool { return live[i].Latency < live[j].Latency })

	if len(live) == 0 {
		log.Printf("[POOL] Ни один сервер не ответил на пинг — беру список как есть")
		return dead
	}

	return append(live, dead...)
}

func (sel PoolSelection) avoided(server models.Server) bool {
	if country := ServerCountry(server); country != "" && sel.isAvoidedCode(country) {
		return true
	}

	// GeoIP is authoritative when the name says nothing useful
	if sel.GeoIP != nil {
		if code, resolved := sel.GeoIP.Inspect(server.Address); resolved && code != "" {
			return true
		}
	}

	return false
}

func (sel PoolSelection) isAvoidedCode(code string) bool {
	code = strings.ToUpper(strings.TrimSpace(code))
	for _, avoided := range sel.AvoidCountries {
		if strings.ToUpper(strings.TrimSpace(avoided)) == code {
			return true
		}
	}
	return false
}

// PoolSelectionFromConfig builds the selection rules out of the panel config.
func PoolSelectionFromConfig(cfg *models.Config, matcher *geoip.Matcher, exits *ExitStore, members *MemberStore) PoolSelection {
	return PoolSelection{
		MaxNodes:         cfg.PoolMaxNodes,
		AvoidCountries:   cfg.AvoidCountries(),
		GeoIP:            matcher,
		ProbeTimeout:     time.Duration(cfg.ProbeTimeoutMs) * time.Millisecond,
		ProbeConcurrency: cfg.ProbeConcurrency,
		Exits:            exits,
		Members:          members.Keys(),
	}
}

// WithCurrentPool tells the selection which endpoints are already in the pool,
// so they are preferred over equally good newcomers.
func (sel PoolSelection) WithCurrentPool(layout PoolLayout) PoolSelection {
	sel.Keep = layout.Endpoints()
	return sel
}
