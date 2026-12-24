//go:build linux && !android && splitwaylab

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"splitway/internal/ipc"
	"splitway/internal/platform/linux"
	"splitway/internal/profile"
	"splitway/internal/rules"
	"splitway/internal/store"
)

func TestUbuntuBindings(t *testing.T) {
	var calls map[string]struct {
		Inputs int
		Result bool
	}
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(filepath.Dir(path), "bindings.json"))
	if err != nil || json.Unmarshal(b, &calls) != nil || len(calls) < 70 {
		t.Fatal("missing or incomplete frontend contract")
	}
	bridge := reflect.TypeOf((*VPN)(nil))
	errType := reflect.TypeFor[error]()
	for name, want := range calls {
		fn, ok := bridge.MethodByName(name)
		if !ok {
			t.Errorf("no binding for %s", name)
			continue
		}
		results := fn.Type.NumOut()
		if results > 0 && fn.Type.Out(results-1) == errType {
			results--
		}
		if fn.Type.NumIn()-1 != want.Inputs || results > 1 || (results == 1) != want.Result {
			t.Errorf("mismatched frontend call %s", name)
		}
	}
	if !t.Failed() {
		fmt.Printf("PASS %d shared WebView methods and argument counts\n", len(calls))
	}
}

func samples(t *testing.T) map[string]string {
	t.Helper()
	var fixtures map[string]string
	b, e := os.ReadFile(filepath.Join(os.Getenv("HOME"), "samples.json"))
	if e != nil || json.Unmarshal(b, &fixtures) != nil || len(fixtures) < 2 {
		t.Fatal("lab profiles missing")
	}
	return fixtures
}

func TestUbuntuSamples(t *testing.T) {
	v := testDesktop(t)
	for name, text := range samples(t) {
		t.Run(name, func(t *testing.T) {
			p, e := v.ImportProfile(text, name)
			if e != nil {
				t.Fatal("import", e)
			}
			q, e := v.lib.connectRequest(p.ID)
			if e != nil {
				t.Fatal("restoring profile", e)
			}
			next, _, e := linux.ParseProfile(q.Link, "")
			if e != nil || p.Server != next.Server() || p.Protocol != next.Protocol {
				t.Fatal("changed endpoint or protocol")
			}
			if !q.KillSwitch || !q.Stats || !q.LAN {
				t.Fatal("desktop options lost")
			}
		})
	}
}

func TestUbuntuDelay(t *testing.T) {
	v := testDesktop(t)
	v.dial = dialService
	samples := samples(t)
	for _, name := range []string{"VLESS TLS TCP", "Trojan", "WireGuard"} {
		if _, err := v.ImportProfile(samples[name], name); err != nil {
			t.Fatal(name, err)
		}
	}
	result, err := v.Latency()
	if err != nil || len(result) != 3 {
		t.Fatal("latency query failed", err)
	}
	for _, item := range result {
		if item.NoAnswer || item.RTTMs <= 0 {
			t.Fatal("missing delay", item.Via)
		}
	}
	fmt.Println("PASS inactive proxy HTTPS delay and native ICMP median")
}

// Run separately on the isolated X display. The screen reader must recover
// the right payload and dismiss the viewer before ConfirmShare can return.
func TestUbuntuNativeQR(t *testing.T) {
	v := testDesktop(t)
	v.desktop.showQR = showNativeQR
	sub, err := v.AddSubscription("https://feed.test/qa")
	if err != nil || len(sub.ProfileIDs) != 1 {
		t.Fatal("private HTTPS feed", err)
	}
	qr := v.PrepareShare(sub.ID, "", "qr", "subscription")
	if qr.ID == "" || v.ConfirmShare(qr.ID) != "shown" {
		t.Fatal("native viewer did not finish")
	}
	if v.ConfirmShare(qr.ID) != "changed" {
		t.Fatal("share approval reused")
	}
}

// The GUI has its own disposable home, keyring and network namespace. A
// failed failover test must never suppress the window or its screenshots.
func TestUbuntuWindowSetup(t *testing.T) {
	if os.Geteuid() == 0 || os.Getenv("XDG_CONFIG_HOME") != "/run/qa-home/.config" {
		t.Fatal("expected the isolated desktop account")
	}
	dir := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "splitway")
	v := &VPN{ctx: t.Context(), lib: newLibrary(dir), status: idle()}
	v.setupCatalog()
	primary, _, listID := seedDesktop(t, v)
	list, err := v.GetRuleList(listID)
	if err != nil {
		t.Fatal(err)
	}
	list.Rules = []rules.Rule{{Kind: rules.IP, Value: "198.51.100.11"}}
	if _, err := v.SaveRuleList(list); err != nil {
		t.Fatal(err)
	}
	if _, err := v.lib.settings.Update(func(s *store.Settings) error {
		s.LastProfileID = primary.ID
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := desktopNotice(desktopName, "Desktop notifications are working."); err != nil {
		t.Fatal(err)
	}
	if err := updateNotice(t.Context(), "Test release", func() {}); err != nil {
		t.Fatal(err)
	}
	fmt.Println("PASS desktop and update notification identity")
}

func seedDesktop(t *testing.T, v *VPN) (Profile, Profile, string) {
	t.Helper()
	fixtures := samples(t)
	off, en := "off", "en"
	if _, err := v.SetSettings(ipc.SettingsParams{Language: &en, UpdateCheck: &off}); err != nil {
		t.Fatal(err)
	}
	primary, err := v.ImportProfile(fixtures["VLESS TLS TCP"]+"#Primary", "")
	if err != nil {
		t.Fatal("primary encrypted import", err)
	}
	fallback, err := v.ImportProfile(strings.Replace(fixtures["VLESS TLS WebSocket"], "@10.77.0.2:", "@backup-relay.test:", 1)+"#Backup", "")
	if err != nil {
		t.Fatal("fallback encrypted import", err)
	}
	if _, err = v.SetFailover(primary.ID, fallback.ID); err != nil {
		t.Fatal(err)
	}
	pol, err := v.CreatePolicy("QA rules", rules.Blacklist)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = v.SetProfilePolicy(primary.ID, pol.ID); err != nil {
		t.Fatal(err)
	}
	return primary, fallback, pol.ListID
}

func TestUbuntuClient(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Fatal("desktop must never run as root")
	}
	samples := samples(t)
	dir, e := os.UserConfigDir()
	if e != nil {
		t.Fatal(e)
	}
	dir = filepath.Join(dir, "splitway")
	var applied, switched atomic.Bool
	v := &VPN{relayLookup: net.DefaultResolver.LookupNetIP, lookupConnected: linux.LookupConnected, ctx: t.Context(), lib: newLibrary(dir), status: idle(), dial: dialService, emit: func(event string, value any) {
		if event == "policy.applied" {
			applied.Store(true)
		}
		if event == "session.failover" {
			switched.Store(true)
		}
	}}
	v.setupCatalog()
	defer func() {
		if err := v.disconnectAndWait(); err != nil {
			t.Error(err)
		}
	}()
	until := func(label string, limit int, condition func() bool) {
		t.Helper()
		end := time.Now().Add(time.Duration(limit) * time.Second)
		const interval = 180 * time.Millisecond
		reserve := 10 * time.Minute
		for {
			before := time.Now()
			if condition() {
				fmt.Println("PASS", label)
				return
			}
			if !time.Now().Before(end) {
				break
			}
			time.Sleep(interval)
			// A paused guest can miss every poll. Keep the original route,
			// profile, counters and protection assertions. Only time lost
			// between observations has a limited extra allowance.
			if gap := time.Since(before); gap >= 5*time.Second && reserve > 0 {
				lost := min(gap-interval, reserve)
				reserve -= lost
				end = end.Add(lost)
				fmt.Println("PAUSE client-poll", lost.Milliseconds())
			}
		}
		s := v.Status()
		code := ""
		if s.LastError != nil {
			code = s.LastError.Code
		}
		t.Fatalf("%s timeout state=%s code=%s", label, s.State, code)
	}
	check := func(label string, ok bool) {
		t.Helper()
		if !ok {
			t.Fatal(label)
		}
		fmt.Println("PASS", label)
	}
	check("ordinary user has authenticated service access", v.StartService() == nil)
	primary, fallback, listID := seedDesktop(t, v)
	other := newLibrary(dir)
	ps, e := other.ListProfiles()
	check("Secret Service reopens two profiles", e == nil && len(ps) == 2 && ps[0].FailoverProfileID == fallback.ID)
	b, _ := os.ReadFile(filepath.Join(dir, "profiles.json"))
	check("profile document does not reveal transport options", len(b) > 0 && !strings.Contains(string(b), "relay.test") && !strings.Contains(string(b), "vless://"))
	if e = v.Connect(primary.ID); e != nil {
		t.Fatal(e)
	}
	until("desktop receives verified connection", 38, func() bool { return v.Status().State == "Connected" })
	first := v.Status().TrafficEpoch
	readings, e := v.Latency()
	check("active tunnel latency and independent backup probe", e == nil && readings[primary.ID].RTTMs > 0 && readings[fallback.ID].RTTMs > 0)
	httpSource := func() string {
		c := http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
		resp, e := c.Get("http://198.51.100.11:8080/")
		if e != nil {
			return ""
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 80))
		return string(b)
	}
	check("desktop full tunnel", httpSource() == "198.51.100.11")
	explanation, err := v.Explain(primary.ID, rules.Domain, "https://target.test/qa")
	check("connected route checker resolves through the VPN", err == nil && explanation.Action == rules.Tunnel && len(explanation.ResolvedIPs) > 0 && explanation.ResolvedIPs[0].String() == "192.0.2.10")
	until("live proxy totals and epoch", 10, func() bool {
		s := v.Status()
		return first != "" && s.TrafficState == "available" && s.BytesUp > 0 && s.BytesDown > 0
	})
	list, e := v.GetRuleList(listID)
	if e != nil {
		t.Fatal(e)
	}
	list.Rules = []rules.Rule{{Kind: rules.IP, Value: "198.51.100.11"}}
	if _, e = v.SaveRuleList(list); e != nil {
		t.Fatal(e)
	}
	until("desktop applies edits without a reconnect", 18, func() bool { return applied.Load() && v.Status().TrafficEpoch == first && httpSource() == "10.77.0.1" })
	if e = os.WriteFile(filepath.Join(os.Getenv("HOME"), "interrupt"), nil, 0600); e != nil {
		t.Fatal(e)
	}
	until("automatic failover after primary outage", 105, func() bool {
		s := v.Status()
		return switched.Load() && s.State == "Connected" && s.ProfileID == fallback.ID && s.TrafficEpoch != "" && s.TrafficEpoch != first
	})
	check("fallback uses its own policy", httpSource() == "198.51.100.11")
	// A failed lookup during a protected switch must keep the original
	// connection, its counters and the working route intact.
	beforeSwitch := v.Status()
	missing, e := v.ImportProfile(strings.Replace(samples["VLESS TLS gRPC"], "@10.77.0.2:", "@missing.test:", 1)+"#Missing", "")
	if e != nil {
		t.Fatal("import unresolved profile", e)
	}
	if e = v.Connect(missing.ID); e != nil {
		t.Fatal(e)
	}
	until("unresolved switch keeps verified VPN and original route", 15, func() bool {
		s := v.Status()
		return v.Operation().Kind == "" && s.State == "Connected" && s.ProfileID == fallback.ID &&
			s.TrafficEpoch == beforeSwitch.TrafficEpoch && httpSource() == "198.51.100.11"
	})
	if e = os.WriteFile(filepath.Join(os.Getenv("HOME"), "restore"), nil, 0600); e != nil {
		t.Fatal(e)
	}
	// The root-owned lab signals when the primary is reachable again.
	// A sleep cannot guarantee that the observer has processed the request.
	until("backup still protected after primary restoration", 20, func() bool {
		_, err := os.Stat("/run/qa/relay-restored")
		s := v.Status()
		return err == nil && v.Operation().Kind == "" && s.State == "Connected" &&
			s.ProfileID == fallback.ID && s.TrafficEpoch != "" && httpSource() == "198.51.100.11"
	})
	third, e := v.ImportProfile(strings.Replace(samples["VLESS TLS gRPC"], "@10.77.0.2:", "@switch-relay.test:", 1)+"#Third", "")
	if e != nil {
		t.Fatal("import third profile", e)
	}
	if e = v.Connect(third.ID); e != nil {
		t.Fatal(e)
	}
	until("protected switch resolves a new relay before closing VPN DNS", 45, func() bool {
		s := v.Status()
		return s.State == "Connected" && s.ProfileID == third.ID && httpSource() == "198.51.100.11"
	})
	if e = v.Connect(primary.ID); e != nil {
		t.Fatal(e)
	}
	until("profile switch restores original routing", 43, func() bool {
		return v.Status().State == "Connected" && v.Status().ProfileID == primary.ID && httpSource() == "10.77.0.1"
	})
	if e = v.disconnectAndWait(); e != nil {
		t.Fatal(e)
	}
	check("desktop disconnect cleanly releases lock", v.Status().State == "Disconnected" && !v.Link().Blocked)
	check("removing the unresolved test profile", v.DeleteProfile(missing.ID) == nil)
	check("removing the temporary third profile", v.DeleteProfile(third.ID) == nil)
	subctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	c, e := dialService(subctx)
	if e != nil {
		t.Fatal(e)
	}
	c.Close()
	p, e := v.lib.profiles.Get(primary.ID)
	check("failover persisted", e == nil && p.Protocol == profile.VLESS && p.FailoverProfileID == fallback.ID)
}

func TestUbuntuPortal(t *testing.T) {
	v := &VPN{desktop: desktopIO{openURL: openProjectURL}}
	if err := v.OpenRepository(); err != nil {
		t.Fatal(err)
	}
	if err := openProjectURL(releasePage + "v1.2.3"); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"http://test.invalid", "file:///tmp/other", releasePage + "v1.0.0?debug"} {
		if openProjectURL(target) == nil {
			t.Fatal("unexpected project destination")
		}
	}
}
