//go:build (linux && !android) || darwin

package linux

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"splitway/internal/engine/singbox"
	"splitway/internal/policy"
	"splitway/internal/rules"
)

func TestAppPlanAndMatching(t *testing.T) {
	executable, err := filepath.EvalSymlinks("/bin/sh")
	if err != nil {
		t.Fatal(err)
	}
	entry := rules.Rule{Kind: rules.App, Value: executable}
	for _, mode := range []rules.Mode{rules.Blacklist, rules.Whitelist} {
		plan, err := Plan(mode, []rules.Rule{entry})
		if err != nil || len(plan.Apps) != 1 || plan.Apps[0] != executable {
			t.Fatalf("missing executable in %s", mode)
		}
	}
	if _, err := Plan(rules.Whitelist, []rules.Rule{entry, entry}); err == nil {
		t.Fatal("duplicate app")
	}
	for _, bad := range []string{"relative", "/proc/self/exe", "/dev/null", "/run/does-not-exist", "/bin/../bin/sh", "/usr/bin", "/bin/sh\x00", "/bin/sh\n", "/run/helper (deleted)"} {
		if _, err := Plan(rules.Blacklist, []rules.Rule{{Kind: rules.App, Value: bad}}); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}

func TestLinuxExactPath(t *testing.T) {
	app := rules.Rule{Kind: rules.App, Value: "/opt/Sample/App+V2.[binary]"}
	other := rules.Rule{Kind: rules.App, Value: strings.ToLower(app.Value)}
	norm, err := rules.NormalizeAll([]rules.Rule{app, other})
	if err != nil || len(norm) != 2 {
		t.Fatal("distinct executable names folded together")
	}
	for _, path := range []string{app.Value, other.Value, "/opt/Sample/other", "/opt/Sample/ApppV2ab"} {
		result := rules.Match([]rules.Rule{app}, rules.Whitelist, rules.Target{App: path}, nil)
		if (result.Action == rules.Tunnel) != (path == app.Value) {
			t.Fatal("not an exact match", path)
		}
	}
}

func TestLinuxAppConfig(t *testing.T) {
	p, s, err := ParseVLESS(strings.Replace(sampleLink, "example.org", "192.0.2.9", 1))
	if err != nil {
		t.Fatal(err)
	}
	x, err := singbox.NewProxy(nil).Prepare(t.Context(), p, s)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []rules.Mode{rules.Blacklist, rules.Whitelist} {
		plan := policy.Plan{Mode: mode, Apps: []string{"/opt/Foo/[a-z].*"}}
		files := singbox.PolicyFiles{LiveRules: true, Dir: t.TempDir()}
		if err := files.Update(plan); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(filepath.Join(files.Dir, singbox.RouteSetTag+".json"))
		if err != nil || !bytes.Contains(raw, []byte(`"process_path"`)) || bytes.Contains(raw, []byte(`"process_path_regex"`)) {
			t.Fatal("expected literal Linux path")
		}
		config, err := files.Compile(x, plan, nil)
		if err != nil {
			t.Fatal(err)
		}
		var c struct {
			Route struct {
				Rules []struct {
					Action, Outbound string
					Invert           bool
					Paths            []string `json:"process_path_regex"`
				}
				Lookup bool `json:"find_process"`
			}
		}
		if json.Unmarshal(config, &c) != nil || !c.Route.Lookup {
			t.Fatal("process lookup off")
		}
		guard, dns, list := -1, -1, -1
		for i, r := range c.Route.Rules {
			if r.Action == "hijack-dns" {
				dns = i
			}
			if r.Action == "reject" && r.Invert && len(r.Paths) > 0 {
				guard = i
			}
			if r.Outbound != "" {
				list = i
			}
		}
		if dns < 0 || guard <= dns || list <= guard {
			t.Fatal("missing process guard, or incorrect order")
		}
		if binary := os.Getenv("SPLITWAY_CHECK_CORE"); binary != "" {
			cmd := exec.CommandContext(t.Context(), binary, "check", "-c", "stdin")
			cmd.Stdin = bytes.NewReader(config)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("synthetic application config: %v: %s", err, out)
			}
		}
	}
}
