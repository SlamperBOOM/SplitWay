//go:build (linux && !android) || darwin

package main

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"splitway/internal/rules"
)

func TestPolicyRoundtrip(t *testing.T) {
	l, _ := testLibrary(t)
	p, err := l.ImportProfile(testVLESS, "")
	if err != nil {
		t.Fatal(err)
	}
	pol, err := l.CreatePolicy("Sites", rules.Blacklist)
	if err != nil {
		t.Fatal(err)
	}
	list, err := l.GetRuleList(pol.ListID)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []rules.Rule{{Kind: rules.App, Value: `C:\Users\lab\app.exe`}, {Kind: rules.IP, Value: "fdfe:dcba:9876::1"}} {
		if normalized, _ := l.NormalizeRule(bad); normalized != nil {
			t.Fatal("unsupported rule preview")
		}
		list.Rules = []rules.Rule{bad}
		if _, err := l.SaveRuleList(list); err == nil {
			t.Fatal("unsupported rule saved")
		}
	}
	list.Rules = []rules.Rule{{Kind: rules.Domain, Value: "EXAMPLE.org.", Comment: "Private note"}, {Kind: rules.CIDR, Value: "203.0.113.42/24"}}
	if _, err := l.SaveRuleList(list); err != nil {
		t.Fatal(err)
	}
	if _, err := l.SaveRuleList(list); err == nil || !strings.HasPrefix(err.Error(), "RULE_LIST_CHANGED:") {
		t.Fatal("stale edit accepted")
	}
	if _, err := l.SetProfilePolicy(p.ID, "missing"); err == nil {
		t.Fatal("dangling policy allowed")
	}
	if _, err := l.SetProfilePolicy(p.ID, pol.ID); err != nil {
		t.Fatal(err)
	}
	if err := l.DeletePolicy(pol.ID); err == nil {
		t.Fatal("deleted policy in use")
	}
	for _, tc := range []struct {
		mode   rules.Mode
		action rules.Action
	}{{rules.Blacklist, rules.Bypass}, {rules.Whitelist, rules.Tunnel}} {
		pol.Mode = tc.mode
		if _, err := l.SavePolicy(pol); err != nil {
			t.Fatal(err)
		}
		if raw, mode, rs, err := l.connection(p.ID); err != nil || !restoresProfile(raw) || mode != tc.mode || len(rs) != 2 || rs[0].Value != "example.org" || rs[0].Comment != "" || rs[1].Value != "203.0.113.0/24" {
			t.Fatal("wrong connection policy")
		}
		for _, value := range []string{"https://EXAMPLE.org/path", "https://203.0.113.10/"} {
			e, err := l.Explain(p.ID, rules.Domain, value)
			if err != nil || e.Action != tc.action || e.MatchedRule == nil {
				t.Fatalf("bad preview: %#v %v", e, err)
			}
		}
	}
	if _, err := l.SetProfilePolicy(p.ID, ""); err != nil {
		t.Fatal(err)
	}
	if err := l.DeletePolicy(pol.ID); err != nil {
		t.Fatal(err)
	}
}

func TestMissingPolicyDoesNotFallBack(t *testing.T) {
	l, _ := testLibrary(t)
	p, err := l.ImportProfile(testVLESS, "")
	if err != nil {
		t.Fatal(err)
	}
	p.PolicyID = "missing"
	if err := l.data.Save("profiles", 1, []Profile{p}); err != nil {
		t.Fatal(err)
	}
	if raw, _, _, err := l.connection(p.ID); err == nil || raw != "" {
		t.Fatal("secret returned for a missing policy")
	}
}

func TestExplainDoesNotSendVPNResolverDirect(t *testing.T) {
	l, _ := testLibrary(t)
	p, err := l.ImportProfile(testVLESS, "")
	if err != nil {
		t.Fatal(err)
	}
	pol, err := l.CreatePolicy("Sites", rules.Whitelist)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.SetProfilePolicy(p.ID, pol.ID); err != nil {
		t.Fatal(err)
	}
	e, err := l.Explain(p.ID, rules.IP, "1.1.1.1")
	if err != nil || e.Action != rules.Tunnel {
		t.Fatal("proxy resolver should use VPN")
	}
	if _, err := l.Explain(p.ID, rules.IP, "2001:db8::1"); err == nil {
		t.Fatal("unsupported IPv6 route predicted")
	}
}

func TestModeChangeChecksExistingRules(t *testing.T) {
	l, _ := testLibrary(t)
	p, err := l.CreatePolicy("Sites", rules.Whitelist)
	if err != nil {
		t.Fatal(err)
	}
	list, err := l.GetRuleList(p.ListID)
	if err != nil {
		t.Fatal(err)
	}
	list.Rules = []rules.Rule{{Kind: rules.IP, Value: "1.1.1.1"}}
	if _, err := l.SaveRuleList(list); err != nil {
		t.Fatal(err)
	}
	p.Mode = rules.Blacklist
	if _, err := l.SavePolicy(p); err == nil {
		t.Fatal("mode switch would bypass the exit resolver")
	}
	if before, err := l.GetPolicy(p.ID); err != nil || before.Mode != rules.Whitelist {
		t.Fatal("failed switch modified the saved policy")
	}
}

func TestApplicationPreviewAndExplain(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("needs a Linux ELF executable")
	}
	l, _ := testLibrary(t)
	p, err := l.ImportProfile(testVLESS, "")
	if err != nil {
		t.Fatal(err)
	}
	pol, err := l.CreatePolicy("Apps", rules.Whitelist)
	if err != nil {
		t.Fatal(err)
	}
	list, err := l.GetRuleList(pol.ListID)
	if err != nil {
		t.Fatal(err)
	}
	shell := rules.Rule{Kind: rules.App, Value: "/bin/sh"}
	want, err := filepath.EvalSymlinks(shell.Value)
	if err != nil {
		t.Fatal(err)
	}
	n, err := l.NormalizeRule(shell)
	if err != nil || n == nil || n.Value != want {
		t.Fatal("symlink not resolved")
	}
	list.Rules = []rules.Rule{*n}
	if _, err := l.SaveRuleList(list); err != nil {
		t.Fatal(err)
	}
	if _, err := l.SetProfilePolicy(p.ID, pol.ID); err != nil {
		t.Fatal(err)
	}
	e, err := l.Explain(p.ID, rules.App, shell.Value)
	if err != nil || e.Target != want || e.Action != rules.Tunnel || e.MatchedRule == nil {
		t.Fatal("wrong app decision", err)
	}
}

func TestRejectScriptsAndInvalidFiles(t *testing.T) {
	var h [52]byte
	copy(h[:], "#!/bin/sh\necho hello\n")
	if executableHeader(h) {
		t.Fatal("script accepted")
	}
	copy(h[:], "\x7fELF\x02\x01\x01")
	h[16], h[17], h[18], h[19] = 3, 0, 62, 0
	if executableHeader(h) {
		t.Fatal("shared object without entry point accepted")
	}
	h[24] = 1
	if !executableHeader(h) {
		t.Fatal("x86_64 PIE rejected")
	}
	h[16] = 1
	if executableHeader(h) {
		t.Fatal("relocatable object accepted")
	}
	if missing := new(VPN).MissingPaths([]string{"/opt/does-not-exist", "/proc/self/exe"}); len(missing) != 2 {
		t.Fatal("stale entries hidden")
	}
}

func TestExplainProtectedLAN(t *testing.T) {
	l, _ := testLibrary(t)
	p, err := l.ImportProfile(testVLESS, "")
	if err != nil {
		t.Fatal(err)
	}
	if e, err := l.Explain(p.ID, rules.IP, "192.168.10.11"); err != nil || e.Action != rules.Bypass {
		t.Fatal("LAN bypass must match active protection policy")
	}
	if _, err := l.UpdateProfile(p.ID, p.Name, false); err != nil {
		t.Fatal(err)
	}
	if e, err := l.Explain(p.ID, rules.IP, "192.168.10.11"); err != nil || e.Action != rules.Bypass {
		t.Fatal("unprotected LAN should be bypassed")
	}
}
