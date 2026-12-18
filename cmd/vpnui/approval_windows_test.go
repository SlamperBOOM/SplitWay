package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"splitway/internal/ipc"
	"splitway/internal/store"
)

func TestShareHandoff(t *testing.T) {
	a := shareApproval{ShareExportParams: ipc.ShareExportParams{ShareTarget: ipc.ShareTarget{SubscriptionID: store.NewID()}, Revision: strings.Repeat("a", 64)}, Action: "copy", Scope: "subscription"}
	raw, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	raw = append(raw, '\n')
	if got, ok := readApproval(bytes.NewReader(raw), shareFlag); !ok || got != a {
		t.Fatal("valid handoff failed")
	}
	for _, c := range []struct{ flag, body string }{
		{shareFlag, strings.TrimSpace(string(raw))},
		{shareFlag, strings.TrimSpace(string(raw)) + " {}\n"},
		{shareFlag, strings.Replace(string(raw), `"subscription"`, `"profile"`, 1)},
		{qrFlag, string(raw)}, {"invalid", string(raw)}, {shareFlag, "{}"}, {shareFlag, strings.Repeat(" ", 1024) + string(raw)},
		{shareFlag, strings.Replace(string(raw), a.Revision, "", 1)},
		{shareFlag, strings.Replace(string(raw), a.SubscriptionID, "../data", 1)},
		{shareFlag, strings.Replace(string(raw), "{", `{"secretRef":"not-allowed",`, 1)},
	} {
		if _, ok := readApproval(strings.NewReader(c.body), c.flag); ok {
			t.Fatal("invalid handoff accepted")
		}
	}
	if !approvalID.MatchString(store.NewID()) {
		t.Fatal("locator rejected")
	}
	for _, locator := range []string{"", `..\x`, "--share-copy", "not-an-id"} {
		if _, ok := receiveApproval(shareFlag, locator); ok {
			t.Fatal("invalid pipe accepted")
		}
	}
	if runShareHelper([]string{shareFlag, store.NewID(), store.NewID()}) != shareDenied {
		t.Fatal("legacy CLI accepted")
	}
}
