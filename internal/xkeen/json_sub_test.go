package xkeen

import (
	"encoding/base64"
	"testing"
)

const sampleJSONSub = `[
  {
    "remarks": "🇪🇺 🚀Авто | Лучший сервер ⚡⚡",
    "outbounds": [
      {"tag": "proxy-a", "protocol": "vless", "settings": {"vnext": [{"address": "fi.example.com", "port": 8443, "users": [{"id": "11111111-2222-3333-4444-555555555555", "encryption": "none", "flow": "xtls-rprx-vision"}]}]}, "streamSettings": {"network": "tcp", "security": "reality", "realitySettings": {"serverName": "rzd.ru", "publicKey": "PUB1", "shortId": "aa11", "fingerprint": "firefox"}}},
      {"tag": "proxy-b", "protocol": "vless", "settings": {"vnext": [{"address": "de.example.com", "port": 443, "users": [{"id": "11111111-2222-3333-4444-555555555555", "encryption": "none", "flow": "xtls-rprx-vision"}]}]}, "streamSettings": {"network": "tcp", "security": "reality", "realitySettings": {"serverName": "zoom.us", "publicKey": "PUB2", "shortId": "bb22", "fingerprint": "firefox"}}},
      {"tag": "direct", "protocol": "freedom"}
    ]
  },
  {
    "remarks": "🇫🇮⚡Финляндия-1",
    "outbounds": [
      {"tag": "proxy", "protocol": "vless", "settings": {"vnext": [{"address": "fi.example.com", "port": 8443, "users": [{"id": "11111111-2222-3333-4444-555555555555", "encryption": "none", "flow": "xtls-rprx-vision"}]}]}, "streamSettings": {"network": "tcp", "security": "reality", "realitySettings": {"serverName": "rzd.ru", "publicKey": "PUB1", "shortId": "aa11", "fingerprint": "firefox"}}},
      {"tag": "direct", "protocol": "freedom"},
      {"tag": "block", "protocol": "blackhole"}
    ]
  },
  {
    "remarks": "🇨🇭🎮Швейцария GAMING",
    "outbounds": [
      {"tag": "proxy", "protocol": "hysteria", "settings": {"address": "hy.example.com", "port": 8449, "version": 2}}
    ]
  },
  {
    "remarks": "🇮🇹Италия SS",
    "outbounds": [
      {"tag": "proxy", "protocol": "shadowsocks", "settings": {"servers": [{"address": "it.example.com", "port": 2030, "method": "2022-blake3-aes-256-gcm", "password": "secret"}]}}
    ]
  },
  {
    "remarks": "⬇️ Обходы белых списков ⬇️",
    "outbounds": [
      {"tag": "proxy-decoy-se", "protocol": "vless", "settings": {"vnext": [{"address": "se.example.com", "port": 443, "users": [{"id": "11111111-2222-3333-4444-555555555555", "encryption": "none", "flow": "xtls-rprx-vision"}]}]}, "streamSettings": {"network": "tcp", "security": "reality", "realitySettings": {"serverName": "max.ru", "publicKey": "PUB3", "shortId": "cc33", "fingerprint": "firefox"}}},
      {"tag": "proxy-wl-ch", "protocol": "vless", "settings": {"vnext": [{"address": "46.243.142.2", "port": 443, "users": [{"id": "11111111-2222-3333-4444-555555555555", "encryption": "none"}]}]}, "streamSettings": {"network": "ws", "wsSettings": {"path": "/account/refresh", "host": "46.243.142.2"}, "security": "tls", "tlsSettings": {"serverName": "46.243.142.2", "fingerprint": "firefox", "alpn": ["http/1.1"], "verifyPeerCertByName": "api.floweroom.vip"}, "finalmask": {"tcp": [{"type": "fragment", "settings": {"delay": "0", "length": "10-20", "packets": "tlshello"}}]}}}
    ]
  },
  {
    "remarks": "🇹🇷⚪Турция (БС-3)☁️",
    "outbounds": [
      {"tag": "proxy-decoy-fr", "protocol": "vless", "settings": {"vnext": [{"address": "fr.example.com", "port": 8443, "users": [{"id": "11111111-2222-3333-4444-555555555555", "encryption": "none"}]}]}, "streamSettings": {"network": "tcp", "security": "reality", "realitySettings": {"serverName": "rzd.ru", "publicKey": "PUB4", "shortId": "dd44"}}},
      {"tag": "proxy-wl-tr", "protocol": "vless", "settings": {"vnext": [{"address": "wrab.live", "port": 9443, "users": [{"id": "11111111-2222-3333-4444-555555555555", "encryption": "none"}]}]}, "streamSettings": {"network": "xhttp", "xhttpSettings": {"mode": "stream-one", "path": "/api/v2/stream", "extra": {"xPaddingBytes": "50-150"}}, "security": "reality", "realitySettings": {"serverName": "wrab.live", "publicKey": "PUB5", "shortId": "ee55", "fingerprint": "firefox"}}}
    ]
  },
  {
    "remarks": "🇨🇭⚪Швейцария (БС-2)☁️",
    "outbounds": [
      {"tag": "proxy-decoy-se", "protocol": "vless", "settings": {"vnext": [{"address": "se.example.com", "port": 443, "users": [{"id": "11111111-2222-3333-4444-555555555555", "encryption": "none", "flow": "xtls-rprx-vision"}]}]}, "streamSettings": {"network": "tcp", "security": "reality", "realitySettings": {"serverName": "max.ru", "publicKey": "PUB3", "shortId": "cc33", "fingerprint": "firefox"}}},
      {"tag": "proxy-wl-ch", "protocol": "vless", "settings": {"vnext": [{"address": "46.243.142.2", "port": 443, "users": [{"id": "11111111-2222-3333-4444-555555555555", "encryption": "none"}]}]}, "streamSettings": {"network": "ws", "wsSettings": {"path": "/account/refresh", "host": "46.243.142.2"}, "security": "tls", "tlsSettings": {"serverName": "46.243.142.2", "fingerprint": "firefox", "alpn": ["http/1.1"], "verifyPeerCertByName": "api.floweroom.vip"}, "finalmask": {"tcp": [{"type": "fragment", "settings": {"delay": "0", "length": "10-20", "packets": "tlshello"}}]}}}
    ]
  }
]`

func TestParseJSONSubscriptionArray(t *testing.T) {
	servers, err := ParseSubscription(sampleJSONSub)
	if err != nil {
		t.Fatalf("ParseSubscription(JSON): %v", err)
	}
	// Expected: FI-1, IT SS, CH BS-2 (replacing divider), TR BS-3.
	// Auto meta-profile and Hysteria profile are skipped.
	if len(servers) != 4 {
		t.Fatalf("servers = %d (%+v), want 4", len(servers), servers)
	}

	if servers[0].Name != "🇫🇮⚡Финляндия-1" || servers[0].Country != "FI" || servers[0].Address != "fi.example.com" || servers[0].Port != 8443 {
		t.Errorf("server[0] = %+v", servers[0])
	}
	if servers[1].Protocol != "shadowsocks" || servers[1].Country != "IT" || servers[1].Port != 2030 {
		t.Errorf("server[1] = %+v", servers[1])
	}
	if servers[2].Name != "🇨🇭⚪Швейцария (БС-2)☁️" || servers[2].Country != "CH" || servers[2].Address != "46.243.142.2" {
		t.Errorf("server[2] = %+v, want CH BS-2 replacing divider", servers[2])
	}
	if servers[3].Name != "🇹🇷⚪Турция (БС-3)☁️" || servers[3].Country != "TR" || servers[3].Address != "wrab.live" || servers[3].Port != 9443 {
		t.Errorf("server[3] = %+v", servers[3])
	}

	// Verify VLESS WS+TLS+vcn+finalmask roundtrips through ParseVLESS + buildOutboundFromURI
	pWS, err := ParseVLESS(servers[2].RawURI)
	if err != nil {
		t.Fatalf("ParseVLESS(CH BS-2): %v", err)
	}
	if pWS.VerifyPeerCertByName != "api.floweroom.vip" || pWS.FinalMask == "" || pWS.Path != "/account/refresh" {
		t.Errorf("parsed WS params = %+v", pWS)
	}
	obWS := buildOutboundFromURI(pWS, "proxy", formatVNext)
	ssWS := obWS["streamSettings"].(map[string]interface{})
	tsWS := ssWS["tlsSettings"].(map[string]interface{})
	if tsWS["verifyPeerCertByName"] != "api.floweroom.vip" {
		t.Errorf("tlsSettings.verifyPeerCertByName = %v, want api.floweroom.vip", tsWS["verifyPeerCertByName"])
	}
	if _, ok := ssWS["finalmask"]; !ok {
		t.Error("expected finalmask in streamSettings")
	}

	// Verify VLESS xhttp+reality+extra roundtrips cleanly
	pXH, err := ParseVLESS(servers[3].RawURI)
	if err != nil {
		t.Fatalf("ParseVLESS(TR BS-3): %v", err)
	}
	if pXH.Network != "xhttp" || pXH.Mode != "stream-one" || pXH.Extra == "" {
		t.Errorf("parsed xhttp params = %+v", pXH)
	}
	obXH := buildOutboundFromURI(pXH, "proxy", formatVNext)
	xs := obXH["streamSettings"].(map[string]interface{})["xhttpSettings"].(map[string]interface{})
	if xs["xPaddingBytes"] != "50-150" {
		t.Errorf("xhttpSettings.xPaddingBytes = %v, want 50-150", xs["xPaddingBytes"])
	}
}

func TestParseJSONSubscriptionSingleObjectAndBase64(t *testing.T) {
	single := `{"outbounds":[
		{"tag":"nl-1","protocol":"vless","settings":{"address":"1.2.3.4","port":443,"id":"aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"}},
		{"tag":"de-2","protocol":"vless","settings":{"address":"5.6.7.8","port":8443,"id":"aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"}},
		{"tag":"direct","protocol":"freedom"}
	]}`
	encoded := base64.StdEncoding.EncodeToString([]byte(single))

	servers, err := ParseSubscription(encoded)
	if err != nil {
		t.Fatalf("ParseSubscription(base64 JSON): %v", err)
	}
	if len(servers) != 2 {
		t.Fatalf("servers = %d, want 2", len(servers))
	}
	if servers[0].Name != "nl-1" || servers[0].Country != "NL" || servers[1].Name != "de-2" || servers[1].Country != "DE" {
		t.Errorf("got %+v", servers)
	}
}
