package linux

import (
	"bytes"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"testing"

	"splitway/internal/engine/singbox"
	"splitway/internal/rules"
)

// Optional real-engine parser check. Requires no network or elevated permissions.
func TestEngineConfig(t *testing.T) {
	for _, mode := range []rules.Mode{rules.Off, rules.Blacklist, rules.Whitelist} {
		t.Run(string(mode), func(t *testing.T) {
			p, s, err := ParseVLESS(strings.Replace(sampleLink, "example.org", "192.0.2.9", 1))
			if err != nil {
				t.Fatal(err)
			}
			x, err := singbox.NewProxy(nil).Prepare(t.Context(), p, s)
			if err != nil || len(x.ServerIPs) != 1 || x.ServerIPs[0] != netip.MustParseAddr("192.0.2.9") {
				t.Fatal("bad relay")
			}
			var list []rules.Rule
			if mode != rules.Off {
				list = []rules.Rule{{Kind: rules.Domain, Value: "example.org"}, {Kind: rules.CIDR, Value: "203.0.113.0/24"}}
			}
			plan, err := Plan(mode, list)
			if err != nil {
				t.Fatal(err)
			}
			files := singbox.PolicyFiles{LiveRules: true, Dir: t.TempDir()}
			if err := files.Update(plan); err != nil {
				t.Fatal(err)
			}
			config, err := files.Compile(x, plan, nil)
			if err != nil {
				t.Fatal(err)
			}
			if binary := os.Getenv("SPLITWAY_CHECK_CORE"); binary != "" {
				cmd := exec.CommandContext(t.Context(), binary, "check", "-c", "stdin")
				cmd.Stdin = bytes.NewReader(config)
				if output, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("synthetic config: %v: %s", err, output)
				}
			}
		})
	}
}
