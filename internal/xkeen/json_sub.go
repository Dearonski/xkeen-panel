package xkeen

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"xkeen-panel/internal/models"
)

type xraySubProfile struct {
	Remarks   string                   `json:"remarks"`
	Outbounds []map[string]interface{} `json:"outbounds"`
}

// parseJSONSubscription parses Xray JSON subscriptions — either an array of
// full Xray config objects (as served by v2rayN / Happ / Liberty-style panels)
// or a single Xray config object. Returns handled=false if the input is not JSON.
func parseJSONSubscription(content string) (servers []models.Server, handled bool, err error) {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" || (trimmed[0] != '[' && trimmed[0] != '{') {
		return nil, false, nil
	}

	var profiles []xraySubProfile
	switch trimmed[0] {
	case '[':
		if err := json.Unmarshal([]byte(trimmed), &profiles); err != nil {
			return nil, false, nil
		}
	case '{':
		var single xraySubProfile
		if err := json.Unmarshal([]byte(trimmed), &single); err != nil {
			return nil, false, nil
		}
		profiles = []xraySubProfile{single}
	}

	// Count profiles that resolve to a single proxy outbound so we know whether
	// multi-outbound balancer meta-profiles (e.g. "Auto / Best server") can be
	// skipped in favor of the individual server profiles.
	hasSingleProfiles := false
	for _, p := range profiles {
		if len(selectProfileOutbounds(p.Outbounds)) == 1 {
			hasSingleProfiles = true
			break
		}
	}

	seen := make(map[string]int) // dedupKey -> index in servers

	for _, p := range profiles {
		outs := selectProfileOutbounds(p.Outbounds)
		if len(outs) == 0 {
			continue
		}
		if len(outs) > 1 && hasSingleProfiles {
			continue
		}

		for _, ob := range outs {
			name := strings.TrimSpace(p.Remarks)
			if len(outs) > 1 || name == "" {
				if tag, _ := ob["tag"].(string); strings.TrimSpace(tag) != "" {
					name = strings.TrimSpace(tag)
				}
			}

			srv, dedupKey, ok := outboundToServer(ob, name)
			if !ok {
				continue
			}

			if prevIdx, dup := seen[dedupKey]; dup {
				// Prefer a profile with a detected country over a decorative divider
				if servers[prevIdx].Country == "" && srv.Country != "" {
					srv.ID = prevIdx
					servers[prevIdx] = srv
				}
				continue
			}

			srv.ID = len(servers)
			seen[dedupKey] = srv.ID
			servers = append(servers, srv)
		}
	}

	if len(servers) == 0 {
		return nil, true, fmt.Errorf("не удалось распарсить ни одного поддерживаемого сервера из JSON-подписки")
	}

	return servers, true, nil
}

// selectProfileOutbounds keeps supported proxy outbounds from a profile,
// dropping service outbounds (direct/block/dns) and decoy outbounds when real
// proxy outbounds are also present.
func selectProfileOutbounds(outbounds []map[string]interface{}) []map[string]interface{} {
	var proxies []map[string]interface{}
	for _, ob := range outbounds {
		if ob == nil || isServiceOutbound(ob) {
			continue
		}
		proto, _ := ob["protocol"].(string)
		switch strings.ToLower(proto) {
		case "vless", "vmess", "trojan", "shadowsocks":
			proxies = append(proxies, ob)
		}
	}
	if len(proxies) <= 1 {
		return proxies
	}

	var nonDecoy []map[string]interface{}
	for _, ob := range proxies {
		tag, _ := ob["tag"].(string)
		if !strings.Contains(strings.ToLower(tag), "decoy") {
			nonDecoy = append(nonDecoy, ob)
		}
	}
	if len(nonDecoy) > 0 {
		return nonDecoy
	}
	return proxies
}

func outboundToServer(ob map[string]interface{}, name string) (models.Server, string, bool) {
	proto := strings.ToLower(strField(ob, "protocol"))
	switch proto {
	case "vless":
		return vlessOutboundToServer(ob, name)
	case "shadowsocks":
		return ssOutboundToServer(ob, name)
	case "trojan":
		return trojanOutboundToServer(ob, name)
	case "vmess":
		return vmessOutboundToServer(ob, name)
	default:
		return models.Server{}, "", false
	}
}

func vlessOutboundToServer(ob map[string]interface{}, name string) (models.Server, string, bool) {
	settings := mapOf(ob["settings"])
	if settings == nil {
		return models.Server{}, "", false
	}

	var addr, uuid, flow, encryption string
	var port int

	if vnext, ok := settings["vnext"].([]interface{}); ok && len(vnext) > 0 {
		entry := mapOf(vnext[0])
		if entry == nil {
			return models.Server{}, "", false
		}
		addr = strField(entry, "address")
		port = toInt(entry["port"])
		if users, ok := entry["users"].([]interface{}); ok && len(users) > 0 {
			if user := mapOf(users[0]); user != nil {
				uuid = strField(user, "id")
				flow = strField(user, "flow")
				encryption = strField(user, "encryption")
			}
		}
	} else {
		addr = strField(settings, "address")
		port = toInt(settings["port"])
		uuid = strField(settings, "id")
		flow = strField(settings, "flow")
		encryption = strField(settings, "encryption")
	}

	if addr == "" || uuid == "" {
		return models.Server{}, "", false
	}
	if port == 0 {
		port = 443
	}
	if name == "" {
		name = addr
	}

	q := url.Values{}
	if encryption != "" {
		q.Set("encryption", encryption)
	}
	if flow != "" {
		q.Set("flow", flow)
	}

	if ss := mapOf(ob["streamSettings"]); ss != nil {
		network := strField(ss, "network")
		if network != "" {
			q.Set("type", network)
		}
		security := strField(ss, "security")
		if security != "" {
			q.Set("security", security)
		}

		if rs := mapOf(ss["realitySettings"]); rs != nil {
			setIfNotEmpty(q, "sni", strField(rs, "serverName"))
			setIfNotEmpty(q, "fp", strField(rs, "fingerprint"))
			setIfNotEmpty(q, "pbk", strField(rs, "publicKey"))
			setIfNotEmpty(q, "sid", strField(rs, "shortId"))
			setIfNotEmpty(q, "spx", strField(rs, "spiderX"))
		}

		if ts := mapOf(ss["tlsSettings"]); ts != nil {
			setIfNotEmpty(q, "sni", strField(ts, "serverName"))
			setIfNotEmpty(q, "fp", strField(ts, "fingerprint"))
			setIfNotEmpty(q, "vcn", strField(ts, "verifyPeerCertByName"))
			if alpn := stringSlice(ts["alpn"]); len(alpn) > 0 {
				q.Set("alpn", strings.Join(alpn, ","))
			}
		}

		switch canonicalNetwork(network) {
		case "ws":
			if ws := mapOf(ss["wsSettings"]); ws != nil {
				setIfNotEmpty(q, "path", strField(ws, "path"))
				host := strField(ws, "host")
				if host == "" {
					host = headerHost(mapOf(ws["headers"]))
				}
				setIfNotEmpty(q, "host", host)
			}
		case "grpc":
			if gs := mapOf(ss["grpcSettings"]); gs != nil {
				setIfNotEmpty(q, "path", strField(gs, "serviceName"))
				if multi, _ := gs["multiMode"].(bool); multi {
					q.Set("mode", "multi")
				}
			}
		case "xhttp":
			if xs := mapOf(ss["xhttpSettings"]); xs != nil {
				setIfNotEmpty(q, "path", strField(xs, "path"))
				setIfNotEmpty(q, "host", strField(xs, "host"))
				setIfNotEmpty(q, "mode", strField(xs, "mode"))
				if extra := mapOf(xs["extra"]); len(extra) > 0 {
					if raw, err := json.Marshal(extra); err == nil {
						q.Set("extra", string(raw))
					}
				}
			}
		case "h2":
			if hs := mapOf(ss["httpSettings"]); hs != nil {
				setIfNotEmpty(q, "path", strField(hs, "path"))
				if hosts := stringSlice(hs["host"]); len(hosts) > 0 {
					q.Set("host", hosts[0])
				}
			}
		}

		if fm := mapOf(ss["finalmask"]); len(fm) > 0 {
			if raw, err := json.Marshal(fm); err == nil {
				q.Set("fm", string(raw))
			}
		}
	}

	u := url.URL{
		Scheme:   "vless",
		User:     url.User(uuid),
		Host:     net.JoinHostPort(addr, strconv.Itoa(port)),
		RawQuery: q.Encode(),
	}
	dedupKey := u.String()
	u.Fragment = name

	return models.Server{
		Name:     name,
		Address:  addr,
		Port:     port,
		Protocol: "vless",
		Country:  detectCountry(name),
		RawURI:   u.String(),
		Latency:  -1,
	}, dedupKey, true
}

func ssOutboundToServer(ob map[string]interface{}, name string) (models.Server, string, bool) {
	settings := mapOf(ob["settings"])
	if settings == nil {
		return models.Server{}, "", false
	}

	var addr, method, password string
	var port int

	if srvs, ok := settings["servers"].([]interface{}); ok && len(srvs) > 0 {
		entry := mapOf(srvs[0])
		if entry == nil {
			return models.Server{}, "", false
		}
		addr = strField(entry, "address")
		port = toInt(entry["port"])
		method = strField(entry, "method")
		password = strField(entry, "password")
	} else {
		addr = strField(settings, "address")
		port = toInt(settings["port"])
		method = strField(settings, "method")
		password = strField(settings, "password")
	}

	if addr == "" || method == "" || password == "" {
		return models.Server{}, "", false
	}
	if port == 0 {
		port = 443
	}
	if name == "" {
		name = addr
	}

	creds := base64.StdEncoding.EncodeToString([]byte(method + ":" + password))
	base := fmt.Sprintf("ss://%s@%s", creds, net.JoinHostPort(addr, strconv.Itoa(port)))
	rawURI := base + "#" + url.QueryEscape(name)

	return models.Server{
		Name:     name,
		Address:  addr,
		Port:     port,
		Protocol: "shadowsocks",
		Country:  detectCountry(name),
		RawURI:   rawURI,
		Latency:  -1,
	}, base, true
}

func trojanOutboundToServer(ob map[string]interface{}, name string) (models.Server, string, bool) {
	settings := mapOf(ob["settings"])
	if settings == nil {
		return models.Server{}, "", false
	}

	var addr, password string
	var port int

	if srvs, ok := settings["servers"].([]interface{}); ok && len(srvs) > 0 {
		entry := mapOf(srvs[0])
		if entry == nil {
			return models.Server{}, "", false
		}
		addr = strField(entry, "address")
		port = toInt(entry["port"])
		password = strField(entry, "password")
	} else {
		addr = strField(settings, "address")
		port = toInt(settings["port"])
		password = strField(settings, "password")
	}

	if addr == "" || password == "" {
		return models.Server{}, "", false
	}
	if port == 0 {
		port = 443
	}
	if name == "" {
		name = addr
	}

	q := url.Values{}
	if ss := mapOf(ob["streamSettings"]); ss != nil {
		setIfNotEmpty(q, "type", strField(ss, "network"))
		setIfNotEmpty(q, "security", strField(ss, "security"))
		if ts := mapOf(ss["tlsSettings"]); ts != nil {
			setIfNotEmpty(q, "sni", strField(ts, "serverName"))
			setIfNotEmpty(q, "fp", strField(ts, "fingerprint"))
		}
	}

	u := url.URL{
		Scheme:   "trojan",
		User:     url.User(password),
		Host:     net.JoinHostPort(addr, strconv.Itoa(port)),
		RawQuery: q.Encode(),
	}
	dedupKey := u.String()
	u.Fragment = name

	return models.Server{
		Name:     name,
		Address:  addr,
		Port:     port,
		Protocol: "trojan",
		Country:  detectCountry(name),
		RawURI:   u.String(),
		Latency:  -1,
	}, dedupKey, true
}

func vmessOutboundToServer(ob map[string]interface{}, name string) (models.Server, string, bool) {
	settings := mapOf(ob["settings"])
	if settings == nil {
		return models.Server{}, "", false
	}
	vnext, ok := settings["vnext"].([]interface{})
	if !ok || len(vnext) == 0 {
		return models.Server{}, "", false
	}
	entry := mapOf(vnext[0])
	if entry == nil {
		return models.Server{}, "", false
	}
	addr := strField(entry, "address")
	port := toInt(entry["port"])
	var uuid string
	if users, ok := entry["users"].([]interface{}); ok && len(users) > 0 {
		if user := mapOf(users[0]); user != nil {
			uuid = strField(user, "id")
		}
	}
	if addr == "" || uuid == "" {
		return models.Server{}, "", false
	}
	if port == 0 {
		port = 443
	}
	if name == "" {
		name = addr
	}

	payload := map[string]interface{}{
		"v":    "2",
		"ps":   name,
		"add":  addr,
		"port": strconv.Itoa(port),
		"id":   uuid,
		"aid":  "0",
		"net":  "tcp",
		"type": "none",
	}
	if ss := mapOf(ob["streamSettings"]); ss != nil {
		if netw := strField(ss, "network"); netw != "" {
			payload["net"] = netw
		}
		if sec := strField(ss, "security"); sec == "tls" {
			payload["tls"] = "tls"
			if ts := mapOf(ss["tlsSettings"]); ts != nil {
				if sni := strField(ts, "serverName"); sni != "" {
					payload["sni"] = sni
				}
			}
		}
	}
	rawJSON, err := json.Marshal(payload)
	if err != nil {
		return models.Server{}, "", false
	}
	rawURI := "vmess://" + base64.StdEncoding.EncodeToString(rawJSON)
	dedupKey := fmt.Sprintf("vmess://%s@%s:%d", uuid, addr, port)

	return models.Server{
		Name:     name,
		Address:  addr,
		Port:     port,
		Protocol: "vmess",
		Country:  detectCountry(name),
		RawURI:   rawURI,
		Latency:  -1,
	}, dedupKey, true
}

func strField(m map[string]interface{}, key string) string {
	s, _ := m[key].(string)
	return s
}

func setIfNotEmpty(q url.Values, key, val string) {
	if val != "" {
		q.Set(key, val)
	}
}

func stringSlice(v interface{}) []string {
	raw, ok := v.([]interface{})
	if !ok {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if s, ok := item.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

func headerHost(headers map[string]interface{}) string {
	for k, v := range headers {
		if strings.EqualFold(k, "Host") {
			if s, ok := v.(string); ok {
				return s
			}
		}
	}
	return ""
}
