package xkeen

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"xkeen-panel/internal/models"
)

func TestMultiSubscriptionLifecycle(t *testing.T) {
	srvMain, _ := subServer(t, body(uriA, uriB))

	var failSecond atomic.Bool
	srvSecond := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failSecond.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Header().Set("profile-title", "base64:"+base64.StdEncoding.EncodeToString([]byte("Liberty VPN")))
		w.Write([]byte(uriC))
	}))
	t.Cleanup(srvSecond.Close)

	dir := t.TempDir()
	sm := NewSubscriptionManager(dir)

	sub1, servers, err := sm.AddSubscription("Main", srvMain.URL, true)
	if err != nil {
		t.Fatalf("AddSubscription(main): %v", err)
	}
	if sub1.ID != "sub-1" || sub1.Name != "Main" || !sub1.UseInPool || len(servers) != 2 {
		t.Fatalf("sub1 = %+v, len=%d", sub1, len(servers))
	}

	// Duplicate URL must be rejected
	if _, _, err := sm.AddSubscription("Dup", srvMain.URL, true); err == nil {
		t.Error("expected duplicate URL error")
	}

	// Second subscription excluded from pool, auto-named from profile-title header
	sub2, servers, err := sm.AddSubscription("", srvSecond.URL, false)
	if err != nil {
		t.Fatalf("AddSubscription(second): %v", err)
	}
	if sub2.Name != "Liberty VPN" || sub2.UseInPool || len(servers) != 3 {
		t.Fatalf("sub2 = %+v, len=%d", sub2, len(servers))
	}

	// Pool selection skips ExcludeFromPool servers unless manually pinned as a pool member
	pool := SelectPoolServers(servers, PoolSelection{MaxNodes: 10})
	if len(pool) != 2 {
		t.Fatalf("pool = %d servers, want 2 (sub-2 excluded)", len(pool))
	}
	for _, s := range pool {
		if s.SubscriptionID == sub2.ID {
			t.Errorf("pool unexpectedly included excluded subscription server %+v", s)
		}
	}

	// Manual pool member overrides ExcludeFromPool
	cKey := NodeKeyOfServer(servers[2])
	poolWithMember := SelectPoolServers(servers, PoolSelection{
		MaxNodes: 10,
		Members:  map[string]bool{cKey: true},
	})
	if len(poolWithMember) != 3 {
		t.Fatalf("pool with manual member = %d, want 3", len(poolWithMember))
	}

	// Partial refresh failure: sub-2 fails, its cached server survives and LastError is recorded
	failSecond.Store(true)
	servers, err = sm.Refresh()
	if err != nil {
		t.Fatalf("Refresh with 1 healthy sub should succeed: %v", err)
	}
	if len(servers) != 3 {
		t.Fatalf("servers after partial refresh = %d, want 3", len(servers))
	}
	data := sm.GetData()
	if len(data.Subscriptions) != 2 || data.Subscriptions[1].LastError == "" {
		t.Errorf("expected LastError on failed sub-2, got %+v", data.Subscriptions)
	}

	// Flip sub-2 UseInPool to true
	usePool := true
	updatedSub, servers, err := sm.UpdateSubscription(sub2.ID, nil, nil, &usePool)
	if err != nil {
		t.Fatalf("UpdateSubscription: %v", err)
	}
	if !updatedSub.UseInPool {
		t.Error("expected sub-2 UseInPool=true")
	}
	if got := SelectPoolServers(servers, PoolSelection{MaxNodes: 10}); len(got) != 3 {
		t.Errorf("pool after enabling sub-2 = %d, want 3", len(got))
	}

	// Remove sub-1, only sub-2 remains
	servers, err = sm.RemoveSubscription(sub1.ID)
	if err != nil {
		t.Fatalf("RemoveSubscription: %v", err)
	}
	if len(servers) != 1 || servers[0].RawURI != uriC {
		t.Fatalf("after removing sub-1 got %+v, want only uriC", servers)
	}
	if sm.GetData().URL != srvSecond.URL {
		t.Errorf("legacy URL = %q, want %q", sm.GetData().URL, srvSecond.URL)
	}
}

func TestLegacySingleSubscriptionMigration(t *testing.T) {
	dir := t.TempDir()
	legacy := `{"url":"https://vpn.example/sub","servers":[{"id":0,"name":"NL","address":"1.1.1.1","port":443,"protocol":"vless","raw_uri":"` + uriA + `","active":true}],"active_id":0}`
	if err := os.WriteFile(filepath.Join(dir, "subscription.json"), []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}

	sm := NewSubscriptionManager(dir)
	if err := sm.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	data := sm.GetData()
	if len(data.Subscriptions) != 1 {
		t.Fatalf("migrated subscriptions = %+v, want 1", data.Subscriptions)
	}
	if data.Subscriptions[0].ID != "sub-1" || data.Subscriptions[0].Name != "vpn.example" || !data.Subscriptions[0].UseInPool {
		t.Errorf("migrated sub = %+v", data.Subscriptions[0])
	}
	if data.Servers[0].SubscriptionID != "sub-1" || data.Servers[0].ExcludeFromPool {
		t.Errorf("migrated server = %+v", data.Servers[0])
	}
}

func TestSourceServersBySubscription(t *testing.T) {
	a := models.Server{ID: 0, Name: "Main-NL", Address: "1.1.1.1", Port: 443, Protocol: "vless", RawURI: uriA, SubscriptionID: "sub-1", SubscriptionName: "Main"}
	b := models.Server{ID: 1, Name: "Liberty-FI", Address: "3.3.3.3", Port: 443, Protocol: "vless", RawURI: uriC, SubscriptionID: "sub-2", SubscriptionName: "Liberty"}

	got := sourceServers(&SiteSource{Subscriptions: []string{"sub-2"}}, []models.Server{a, b}, nil)
	if len(got) != 1 || got[0].Name != "Liberty-FI" {
		t.Errorf("picked %+v, want only Liberty-FI", got)
	}
}
