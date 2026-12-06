package contract

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"customvpnclient/internal/ipc"
	"customvpnclient/internal/policy"
	"customvpnclient/internal/profile"
	"customvpnclient/internal/store"
	"customvpnclient/internal/subscription"
)

func TestIPCSubscription(t *testing.T) {
	var mu sync.Mutex
	body := strings.Join([]string{
		"vless://3f1c2a8e-1111-2222-3333-444455556666@203.0.113.10:443?security=tls&type=ws#Amsterdam",
		"trojan://fake-trojan-password@203.0.113.30:443?security=tls#Berlin",
		"ss://YWVzLTI1Ni1nY206ZmFrZS1zcy1wYXNzd29yZA@203.0.113.40:8388#Paris",
		"tuic://fake@203.0.113.52:443#Tokyo",
	}, "\n")
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/sub/token" {
			http.Error(w, "no", http.StatusNotFound)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Profile-Title", "Lab")
		w.Header().Set("Subscription-Userinfo", "upload=1; download=2; total=1000; expire=1767225600")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	dir := t.TempDir()
	st := store.New(dir)
	pol := &policy.Repo{Store: st}
	sec := &store.Secrets{Dir: filepath.Join(dir, "secrets"), P: xorProtector{}}
	profiles := &profile.Repo{Store: st, Secrets: sec, DefaultPolicy: pol.EnsureDefault}
	svc := &subscription.Service{Store: st, Secrets: sec, Profiles: profiles, Connected: func() string { return "" },
		Fetch: func(ctx context.Context, u string) ([]byte, http.Header, error) {
			return subscription.Fetch(ctx, srv.Client(), u, "test")
		}}
	r := ipc.NewRouter()
	server := ipc.NewServer(r)
	ipc.RegisterSubscription(r, svc, server.Publish)
	name := fmt.Sprintf(`\\.\pipe\CustomVPNClient-contract-sub-%d`, time.Now().UnixNano())
	l, err := ipc.Listen(name)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	go server.Serve(ctx, l) //nolint:errcheck
	c, err := ipc.Dial(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	event := func(id string) {
		t.Helper()
		select {
		case e := <-c.Events():
			if e.Name != "subscription.updated" || string(e.Data) != `{"id":"`+id+`"}` {
				t.Fatalf("event %s %s", e.Name, e.Data)
			}
		case <-ctx.Done():
			t.Fatal("no subscription.updated event")
		}
	}

	wantCode(t, c.Call(ctx, "subscription.add", map[string]string{"url": "http://sub.example.com/x"}, nil), ipc.CodeBadRequest)
	wantCode(t, c.Call(ctx, "subscription.add", map[string]string{"url": "happ://crypt3/AAAA"}, nil), ipc.CodeBadRequest)
	wantCode(t, c.Call(ctx, "subscription.add", map[string]string{"url": srv.URL + "/missing"}, nil), ipc.CodeSubscriptionFetchFailed)
	var list []json.RawMessage
	if err := c.Call(ctx, "subscription.list", nil, &list); err != nil || len(list) != 0 {
		t.Fatalf("after failed adds: %v %d", err, len(list))
	}

	var added ipc.SubscriptionResult
	if err := c.Call(ctx, "subscription.add", map[string]string{"url": srv.URL + "/sub/token"}, &added); err != nil {
		t.Fatal(err)
	}
	s := added.Subscription
	if s.Title != "Lab" || len(s.ProfileIDs) != 3 || len(s.Rejected) != 1 || s.Usage.Total != 1000 || s.Usage.Expire != 1767225600 {
		t.Fatalf("added %+v", s)
	}
	event(s.ID)

	var raw json.RawMessage
	if err := c.Call(ctx, "subscription.list", nil, &raw); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "token") || strings.Contains(string(raw), "urlRef") {
		t.Fatalf("subscription.list shows the URL or its ref: %s", raw)
	}

	mu.Lock()
	body = strings.SplitN(body, "\n", 2)[1] // Amsterdam is gone
	mu.Unlock()
	var refreshed ipc.SubscriptionResult
	if err := c.Call(ctx, "subscription.refresh", map[string]string{"id": s.ID}, &refreshed); err != nil {
		t.Fatal(err)
	}
	if len(refreshed.Subscription.ProfileIDs) != 2 {
		t.Fatalf("after refresh %+v", refreshed.Subscription)
	}
	event(s.ID)
	wantCode(t, c.Call(ctx, "subscription.refresh", map[string]string{"id": "missing"}, nil), ipc.CodeNotFound)
	wantCode(t, c.Call(ctx, "subscription.refresh", map[string]string{}, nil), ipc.CodeBadRequest)

	if err := c.Call(ctx, "subscription.delete", map[string]any{"id": s.ID, "deleteProfiles": true}, nil); err != nil {
		t.Fatal(err)
	}
	event(s.ID)
	if ps, _ := profiles.List(); len(ps) != 0 {
		t.Fatalf("%d profiles left after delete with profiles", len(ps))
	}
	wantCode(t, c.Call(ctx, "subscription.delete", map[string]any{"id": s.ID}, nil), ipc.CodeNotFound)
}
