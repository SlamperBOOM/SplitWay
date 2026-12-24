//go:build windows

package singbox

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"splitway/internal/engine/sidecar"
)

func TestTestConfig(t *testing.T) {
	targets := map[string]Target{
		"p1": {Outbound: json.RawMessage(`{"type":"vless","tag":"vpn","server":"198.51.100.9","server_port":443,"uuid":"fake"}`)},
		"p2": {Interface: "Splitway-AmneziaWG"},
	}
	eth, none := "Ethernet", ""
	b, err := testConfig(targets, &eth, 19090, "s3cret")
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		Outbounds []map[string]any `json:"outbounds"`
		Route     map[string]any   `json:"route"`
		Exp       struct {
			Clash map[string]string `json:"clash_api"`
		} `json:"experimental"`
	}
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `"v2ray_api"`) {
		t.Fatal("latency checks must not start a traffic source")
	}
	tags := map[string]map[string]any{}
	for _, o := range c.Outbounds {
		tags[o["tag"].(string)] = o
	}
	if len(tags) != 2 || tags["p1"]["type"] != "vless" || tags["p1"]["server"] != "198.51.100.9" {
		t.Errorf("proxy outbound not re-tagged: %v", c.Outbounds)
	}
	if tags["p2"]["type"] != "direct" || tags["p2"]["bind_interface"] != "Splitway-AmneziaWG" {
		t.Errorf("tunnel target: %v", tags["p2"])
	}
	if c.Route["default_interface"] != "Ethernet" || c.Route["auto_detect_interface"] != nil {
		t.Errorf("route %v", c.Route)
	}
	if c.Exp.Clash["external_controller"] != "127.0.0.1:19090" || c.Exp.Clash["secret"] != "s3cret" {
		t.Errorf("clash api %v: must listen on loopback with the secret", c.Exp.Clash)
	}
	if b, _ := testConfig(targets, &none, 1, "s"); !strings.Contains(string(b), `"auto_detect_interface":true`) {
		t.Errorf("no bind: sing-box must detect the adapter: %s", b)
	}
	if b, _ := testConfig(targets, nil, 1, "s"); !strings.Contains(string(b), `"route":{}`) {
		t.Errorf("nil bind must bind nothing: %s", b)
	}
	if _, err := testConfig(map[string]Target{"x": {}}, nil, 1, "s"); err == nil {
		t.Error("an empty target was accepted")
	}
}

// TestTesterDelays runs the pinned sing-box against a local web server: a direct target
// answers (a name resolves without a DNS section), an unreachable proxy does not, and the
// config with its secrets is gone afterwards.
func TestTesterDelays(t *testing.T) {
	if _, err := os.Stat(pinnedBinary); err != nil {
		t.Skip("pinned sing-box not fetched (go run ./tools/fetchengines)")
	}
	if _, err := exec.LookPath("cmd"); err != nil {
		t.Skip("not Windows")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer srv.Close()
	dir := t.TempDir()
	bin, _ := filepath.Abs(pinnedBinary)
	tr := &Tester{Bin: bin, WorkDir: dir, URL: strings.Replace(srv.URL, "127.0.0.1", "localhost", 1), Timeout: 1500 * time.Millisecond,
		Verify: func(string) error { return nil }, StartProc: sidecar.StartProcess}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	got, err := tr.Delays(ctx, map[string]Target{
		"direct": {Outbound: json.RawMessage(`{"type":"direct"}`)},
		"dead":   {Outbound: json.RawMessage(`{"type":"vless","server":"192.0.2.1","server_port":443,"uuid":"b3d3b6a0-8f4e-4b8a-9b0e-6f1d2c3b4a5d"}`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if d, ok := got["direct"]; !ok || d <= 0 || d > 1500*time.Millisecond {
		t.Errorf("direct target: %v (all %v)", d, got)
	}
	if _, ok := got["dead"]; ok {
		t.Errorf("an unreachable server has a delay: %v", got)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "latency-*.json")); len(left) != 0 {
		t.Errorf("config with secrets left behind: %v", left)
	}
}
