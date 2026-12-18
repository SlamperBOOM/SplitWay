package ipc

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"splitway/internal/store"
	"splitway/internal/subscription"
)

func requestShare(t *testing.T, r *Router, who Identity, method string, params any) Response {
	t.Helper()
	ctx := context.WithValue(t.Context(), callerKey{}, func() Identity { return who })
	line, err := json.Marshal(map[string]any{"v": 1, "id": "1", "method": method, "params": params})
	if err != nil {
		t.Fatal(err)
	}
	return r.Dispatch(ctx, line)
}

func TestShareAuthorization(t *testing.T) {
	r := NewRouter()
	calls := 0
	id := store.NewID()
	rev := strings.Repeat("a", 64)
	RegisterShare(r, func(s, p, approved string) (subscription.ShareInfo, string, error) {
		calls++
		if s != id || p != "" {
			t.Fatal("wrong target")
		}
		if approved != "" && approved != rev {
			return subscription.ShareInfo{}, "", subscription.ErrNotFound
		}
		return subscription.ShareInfo{Name: "Lab", Revision: rev}, "sensitive", nil
	})
	admin := Identity{SID: "S-1-5-21-1", Administrator: true, InstalledUI: true}
	for _, who := range []Identity{{}, {Administrator: true}, {SID: "S-1-5-21-2", InstalledUI: true}, {SID: "S-1-5-21-1", Administrator: true}} {
		for _, method := range []string{"share.preview", "share.export"} {
			params := map[string]string{"subscriptionId": id}
			if method == "share.export" {
				params["revision"] = rev
			}
			resp := requestShare(t, r, who, method, params)
			if resp.Error == nil || resp.Error.Code != CodeInsufficientRights || resp.Result != nil {
				t.Fatal("unprivileged request did not fail closed")
			}
		}
	}
	for _, params := range []map[string]string{
		{"subscriptionId": id, "revision": rev, "urlRef": store.NewID()},
		{"subscriptionId": id, "revision": rev, "secretRef": store.NewID()},
		{"subscriptionId": "../secrets", "revision": rev},
		{"subscriptionId": id, "profileId": "--tray", "revision": rev},
		{"subscriptionId": id},
	} {
		resp := requestShare(t, r, admin, "share.export", params)
		if resp.Error == nil || resp.Error.Code != CodeBadRequest {
			t.Fatal("unsafe request accepted")
		}
	}
	if calls != 0 {
		t.Fatal("read storage before authorization and validation")
	}
	target := ShareTarget{SubscriptionID: id}
	resp := requestShare(t, r, admin, "share.preview", target)
	b, _ := json.Marshal(resp)
	if resp.Error != nil || strings.Contains(string(b), "sensitive") || !strings.Contains(string(b), rev) {
		t.Fatal("invalid preview")
	}
	resp = requestShare(t, r, admin, "share.export", ShareExportParams{target, strings.Repeat("b", 64)})
	if resp.Error == nil || resp.Result != nil {
		t.Fatal("stale revision accepted")
	}
	resp = requestShare(t, r, admin, "share.export", ShareExportParams{target, rev})
	if resp.Error != nil || resp.Result.(ShareResult).URI != "sensitive" {
		t.Fatal("export failed")
	}
}

func TestShareDescription(t *testing.T) {
	r := NewRouter()
	RegisterShare(r, func(s, p, approved string) (subscription.ShareInfo, string, error) {
		if approved != "" {
			t.Fatal("read a secret before approval")
		}
		return subscription.ShareInfo{Name: "Lab", Revision: strings.Repeat("a", 64)}, "never-return", nil
	})
	target := ShareTarget{SubscriptionID: store.NewID()}
	for _, who := range []Identity{{}, {Administrator: true, SID: "admin"}, {InstalledUI: true}} {
		resp := requestShare(t, r, who, "share.describe", target)
		if resp.Error == nil || resp.Error.Code != CodeInsufficientRights {
			t.Fatal("untrusted caller got a review")
		}
	}
	resp := requestShare(t, r, Identity{SID: "interactive", InstalledUI: true}, "share.describe", target)
	b, _ := json.Marshal(resp)
	if resp.Error != nil || !strings.Contains(string(b), "Lab") || strings.Contains(string(b), "never-return") {
		t.Fatal("wrong review")
	}
}
