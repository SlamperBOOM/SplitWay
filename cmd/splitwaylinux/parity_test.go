//go:build (linux && !android) || darwin

package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"splitway/internal/ipc"
	"splitway/internal/rules"
	"splitway/internal/subscription"
)

func testDesktop(t *testing.T) *VPN {
	t.Helper()
	l, _ := testLibrary(t)
	v := &VPN{lib: l, ctx: t.Context(), status: idle()}
	var path string
	dir := t.TempDir()
	v.desktop = desktopIO{
		save: func(name, _ string) (string, error) { path = filepath.Join(dir, name); return path, nil },
		open: func(_, _ string) (string, error) { return path, nil },
	}
	v.setupCatalog()
	return v
}
func TestDesktopPresetAndRuleExchange(t *testing.T) {
	v := testDesktop(t)
	p, e := v.CreatePolicy("QA", rules.Blacklist)
	if e != nil {
		t.Fatal(e)
	}
	list, e := v.GetRuleList(p.ListID)
	if e != nil {
		t.Fatal(e)
	}
	imported, e := v.ImportRules(list.ID, "Example.org\n*.example.org\n203.0.113.8/24\nEXAMPLE.ORG\n", "append", list.Version)
	if e != nil || imported.Added != 3 || imported.Skipped != 1 {
		t.Fatal("text import", imported, e)
	}
	raw, e := v.ExportRules(list.ID)
	if e != nil || !strings.Contains(raw, "203.0.113.0/24") {
		t.Fatal("text export", e)
	}
	if ok, e := v.SaveTextFile(raw, "rules.txt"); !ok || e != nil {
		t.Fatal(e)
	}
	if s, e := v.OpenTextFile(); s != raw || e != nil {
		t.Fatal("text read", e)
	}
	exp, e := v.PreparePolicyExport(p.ID)
	if e != nil || exp.OmittedApps != 0 {
		t.Fatal(e)
	}
	if ok, e := v.SavePolicyFile(p.Name, exp.Content); !ok || e != nil {
		t.Fatal(e)
	}
	copy, e := v.ImportPolicyFile()
	if e != nil || copy == nil || copy.ID == p.ID {
		t.Fatal("policy exchange", e)
	}
	all, e := v.ListPresets()
	if e != nil || len(all) < 3 {
		t.Fatal("preset list", len(all), e)
	}
	for _, item := range all {
		if _, e := v.ApplyPreset(list.ID, item.ID); e != nil {
			t.Fatal("initial preset", item.ID, e)
		}
		preview, e := v.PreviewPreset(list.ID, item.ID)
		if e != nil || preview.Revision == "" {
			t.Fatal("preset preview", item.ID, e)
		}
		if _, e = v.ConfirmPreset(list.ID, item.ID, "stale"); e == nil {
			t.Fatal("unreviewed revision applied")
		}
		result, e := v.ConfirmPreset(list.ID, item.ID, preview.Revision)
		if e != nil || len(result.List.Rules) < item.RuleCount {
			t.Fatal("apply", item.ID, e)
		}
	}
	if _, e = v.PendingPresetPolicies(); e != nil {
		t.Fatal(e)
	}
	p1, e := v.ImportProfile(testVLESS, "")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = v.SetProfilePolicy(p1.ID, p.ID); e != nil {
		t.Fatal("preset quota", e)
	}
	request, e := v.lib.connectRequest(p1.ID)
	if e != nil || len(request.Rules) <= rules.MaxRules {
		t.Fatal("presets truncated", e)
	}
	if auto, e := v.CheckPresetUpdates(); e != nil || auto.Checked {
		t.Fatal("unexpected online refresh", e)
	}
}
func TestDesktopBackupAndClipboard(t *testing.T) {
	v := testDesktop(t)
	v.desktop.readClipboard = func() string { return testVLESS }
	if !v.ClipboardOffer() {
		t.Fatal("no import offer")
	}
	p, e := v.ImportClipboard()
	if e != nil || v.ClipboardOffer() {
		t.Fatal("repeat offer", e)
	}
	q, e := v.ImportProfile("trojan://synthetic-test@qa.test:443?security=tls#Second", "")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = v.SetFailover(p.ID, p.ID); e == nil {
		t.Fatal("self-failover accepted")
	}
	if _, e = v.SetFailover(p.ID, q.ID); e != nil {
		t.Fatal(e)
	}
	yes := true
	ru := "ru"
	if _, e = v.SetSettings(ipc.SettingsParams{ConnectOnStart: &yes, Language: &ru}); e != nil {
		t.Fatal(e)
	}
	pol, e := v.CreatePolicy("Backup QA", rules.Whitelist)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = v.SetProfilePolicy(p.ID, pol.ID); e != nil {
		t.Fatal(e)
	}
	const password = "local QA sample 123"
	if _, e = v.ExportBackup("tiny"); e == nil {
		t.Fatal("accepted short password")
	}
	if ok, e := v.ExportBackup(password); e != nil || !ok {
		t.Fatal(e)
	}
	if name, e := v.PickBackup(); e != nil || name != "backup.splitway-backup" {
		t.Fatal(e)
	}
	b, e := os.ReadFile(v.backupPath)
	if e != nil || bytes.Contains(b, []byte(testUUID)) || bytes.Contains(b, []byte("synthetic-test")) {
		t.Fatal("backup credential exposure")
	}
	if _, e = v.ImportBackup("wrong passphrase", "replace"); e == nil || !strings.Contains(e.Error(), "BACKUP_PASSWORD") {
		t.Fatal("password handling", e)
	}
	if ps, e := v.ListProfiles(); e != nil || len(ps) != 2 {
		t.Fatal("bad password changed library")
	}
	for _, mode := range []string{"merge", "replace"} {
		counts, e := v.ImportBackup(password, mode)
		if e != nil || counts.Profiles != 2 || counts.Policies != 1 || counts.Lists != 1 {
			t.Fatal(mode, e, counts)
		}
		ps, e := v.ListProfiles()
		if e != nil || len(ps) != map[string]int{"merge": 4, "replace": 2}[mode] {
			t.Fatal(mode, "counts", e)
		}
		if raw, m, _, e := v.lib.connection(p.ID); e != nil || m != rules.Whitelist || !restoresProfile(raw) {
			t.Fatal(mode, "profile restore", e)
		}
		if ps[0].FailoverProfileID != q.ID {
			t.Fatal(mode, "lost failover")
		}
	}
}
func TestDesktopSubscriptionAndShare(t *testing.T) {
	v := testDesktop(t)
	var state atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/qa-secret-feed" {
			w.WriteHeader(404)
			return
		}
		if state.Load() == 2 {
			w.WriteHeader(503)
			return
		}
		w.Header().Set("Profile-Title", "Local QA")
		w.Header().Set("Profile-Update-Interval", "6")
		w.Header().Set("Subscription-Userinfo", "upload=120; download=340; total=1000; expire=2114380800")
		raw := testVLESS + "\ninvalid://bad\n"
		if state.Load() == 1 {
			raw += "trojan://synthetic-test@qa.test:443?security=tls#Extra\n"
		}
		fmt.Fprint(w, base64.StdEncoding.EncodeToString([]byte(raw)))
	}))
	defer server.Close()
	v.lib.subscriptions.Fetch = func(ctx context.Context, u string) ([]byte, http.Header, error) {
		return subscription.Fetch(ctx, server.Client(), u, v.AppVersion())
	}
	if _, e := v.AddSubscription("http://non-tls.test/invalid"); e == nil {
		t.Fatal("plain HTTP accepted")
	}
	feed := server.URL + "/qa-secret-feed"
	sub, e := v.AddSubscription(feed)
	if e != nil || len(sub.ProfileIDs) != 1 || sub.Usage.Download != 340 || sub.IntervalHours != 6 || len(sub.Rejected) != 1 {
		t.Fatal("subscription metadata", e)
	}
	ps, e := v.Subscriptions()
	data, _ := json.Marshal(ps)
	if e != nil || len(ps) != 1 || bytes.Contains(data, []byte("qa-secret-feed")) || bytes.Contains(data, []byte(testUUID)) || sub.URLRef != "" {
		t.Fatal("subscription leaked")
	}
	id := sub.ProfileIDs[0]
	if _, e = v.UpdateProfile(id, "Renamed", false); e != nil {
		t.Fatal(e)
	}
	old := v.PrepareShare(sub.ID, id, "copy", "profile")
	if old.Status != "ready" {
		t.Fatal("share preparation", old.Status)
	}
	state.Store(1)
	sub, e = v.RefreshSubscription(sub.ID)
	if e != nil || len(sub.ProfileIDs) != 2 {
		t.Fatal("refresh", e)
	}
	if v.ConfirmShare(old.ID) != "changed" {
		t.Fatal("stale share allowed")
	}
	p, e := v.lib.profiles.Get(id)
	if e != nil || p.Name != "Renamed" || p.KillSwitch {
		t.Fatal("refresh lost customizations")
	}
	var clip string
	v.desktop.writeClipboard = func(s string) bool { clip = s; return true }
	copy := v.PrepareShare(sub.ID, "", "copy", "subscription")
	if v.ConfirmShare(copy.ID) != "copied" || clip != feed || v.ConfirmShare(copy.ID) != "changed" {
		t.Fatal("single-use approval")
	}
	v.desktop.showQR = func(b []byte, _, _ string) error { _, e := png.Decode(bytes.NewReader(b)); return e }
	qr := v.PrepareShare(sub.ID, id, "qr", "profile")
	if v.ConfirmShare(qr.ID) != "shown" {
		t.Fatal("QR failed")
	}
	decline := v.PrepareShare(sub.ID, id, "copy", "profile")
	v.CancelShare(decline.ID)
	if v.ConfirmShare(decline.ID) != "changed" {
		t.Fatal("share survived cancellation")
	}
	state.Store(2)
	if _, e = v.RefreshSubscription(sub.ID); e == nil || strings.Contains(e.Error(), "qa-secret-feed") {
		t.Fatal("fetch error not redacted")
	}
	if e = v.DeleteSubscription(sub.ID, false); e != nil {
		t.Fatal(e)
	}
	if ps, e := v.ListProfiles(); e != nil || len(ps) != 2 || ps[0].SubscriptionID != "" {
		t.Fatal("detach lost profiles", e)
	}
}

// The Linux transport checks must apply equally to manually added links,
// scheduled refreshes and credentials reconstructed from local storage.
func TestDesktopSubscriptionTransportChecks(t *testing.T) {
	v := testDesktop(t)
	const endpoint = "https://feed.test/synthetic"
	bad := strings.Replace(testVLESS, "security=tls", "security=tls&allowInsecure=1", 1)
	const other = "trojan://synthetic-only@other.example:443?security=tls#Second"
	feed := bad
	v.lib.subscriptions.Fetch = func(context.Context, string) ([]byte, http.Header, error) {
		return []byte(feed), http.Header{}, nil
	}
	if _, err := v.AddSubscription(endpoint); err == nil {
		t.Fatal("unusable feed accepted")
	}
	feed = testVLESS + "\n" + other
	sub, err := v.AddSubscription(endpoint)
	if err != nil || len(sub.ProfileIDs) != 2 {
		t.Fatal("valid feed rejected", err)
	}
	ps, err := v.ListProfiles()
	if err != nil || len(ps) != 2 {
		t.Fatal("wrong number of profiles")
	}
	before := make(map[string]string)
	for _, p := range ps {
		q, err := v.lib.connectRequest(p.ID)
		if err != nil {
			t.Fatal(err)
		}
		before[p.ID] = q.Link
	}
	feed = bad + "\n" + other
	next, err := v.RefreshSubscription(sub.ID)
	if err != nil || len(next.ProfileIDs) != 2 || len(next.Rejected) != 1 || next.TLSChange != nil {
		t.Fatal("mixed feed did not preserve the last working endpoint", err)
	}
	feed = bad
	if _, err = v.RefreshSubscription(sub.ID); err == nil {
		t.Fatal("empty refresh replaced valid profiles")
	}
	for id, link := range before {
		q, err := v.lib.connectRequest(id)
		if err != nil || q.Link != link {
			t.Fatal("valid configuration was modified")
		}
	}
}
