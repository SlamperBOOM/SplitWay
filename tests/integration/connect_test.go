package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"splitway/internal/engine"
	"splitway/internal/engine/fakeadapter"
	"splitway/internal/engine/sidecar"
	"splitway/internal/engine/singbox"
	"splitway/internal/ipc"
	"splitway/internal/logging"
	"splitway/internal/platform/windows"
	"splitway/internal/platform/windows/fake"
	"splitway/internal/platform/windows/wfp"
	"splitway/internal/policy"
	"splitway/internal/profile"
	"splitway/internal/session"
	"splitway/internal/store"
)

var fakeBin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "integration")
	if err != nil {
		panic(err)
	}
	fakeBin = filepath.Join(dir, "fakeengine.exe")
	if out, err := exec.Command("go", "build", "-o", fakeBin, "splitway/tests/fakeengine").CombinedOutput(); err != nil {
		panic(string(out))
	}
	sidecar.StopTimeout = time.Second
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// connectBudget is the SC-007 connect time limit, asserted on the fake engine.
const connectBudget = 10 * time.Second

// modeAdapter runs the fake engine in the mode the test chose for a profile, whatever its
// real protocol settings are.
type modeAdapter struct {
	*fakeadapter.Adapter
	mode string
}

func (a modeAdapter) Prepare(ctx context.Context, p profile.Profile, s engine.Secrets) (engine.Exit, error) {
	p.Settings, _ = json.Marshal(fakeadapter.Settings{Mode: a.mode})
	return a.Adapter.Prepare(ctx, p, s)
}

// dataPlane is a fake sing-box supervisor.
type dataPlane struct {
	singbox.PolicyFiles
	mu     sync.Mutex
	exited chan struct{}
}

func (d *dataPlane) Start(context.Context, []byte) (<-chan struct{}, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.exited = make(chan struct{})
	return d.exited, nil
}

func (d *dataPlane) Stop() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.exited != nil {
		close(d.exited)
		d.exited = nil
	}
}

// platform is what outlives a service process: the WFP filters and the data directory.
type platform struct {
	dir     string
	filters *fake.Filters
	mu      sync.Mutex
	modes   map[string]string // profile ID -> fake engine mode, or "proxy" for the real proxy adapter
	checked []engine.Exit     // exits passed to Probe.Check
}

// service is one run of the service: the same wiring as cmd/vpnsvc with fakes for the engine,
// sing-box, and the platform.
type service struct {
	client *ipc.Client
	mgr    *session.Manager
	stop   context.CancelFunc
	logs   *logging.RotatingFile
}

func startService(t *testing.T, pl *platform) *service {
	t.Helper()
	logs, err := logging.OpenRotating(filepath.Join(pl.dir, "logs"), "vpnsvc.log", 10<<20, 3)
	if err != nil {
		t.Fatal(err)
	}
	log := logging.New(logs, "debug")
	st := store.New(pl.dir)
	if err := (windows.Recovery{Filters: pl.filters, Adapters: &fake.Adapters{}, DNS: &fake.DNS{}, Store: st, Log: log}).Run(); err != nil {
		t.Fatal(err)
	}
	policies := &policy.Repo{Store: st}
	secrets := &store.Secrets{Dir: filepath.Join(pl.dir, "secrets"), P: windows.DPAPI{}}
	profiles := &profile.Repo{Store: st, Secrets: secrets,
		PolicyExists: func(id string) bool { _, err := policies.Get(id); return err == nil }}
	router := ipc.NewRouter()
	router.Log = log
	server := ipc.NewServer(router)
	const planeBin = `C:\engines\sing-box.exe`
	mgr := session.NewManager(session.Deps{
		Profiles: profiles.Get,
		Secrets:  secrets.Get,
		Policies: policies.ForProfile,
		Lists:    policies.GetList,
		Engine: func(p profile.Profile) (session.Engine, error) {
			pl.mu.Lock()
			mode := pl.modes[p.ID]
			pl.mu.Unlock()
			if mode == "proxy" { // an outbound of the data plane: no process, no sidecar (003 US10)
				return session.Engine{Adapter: singbox.NewProxy(func(context.Context, string) ([]netip.Addr, error) {
					return []netip.Addr{netip.MustParseAddr("198.51.100.9")}, nil
				}), Protect: wfp.Protector(pl.filters, singbox.TunName, planeBin)}, nil
			}
			return session.Engine{Adapter: modeAdapter{fakeadapter.New(fakeBin), mode}, Protect: wfp.Protector(pl.filters, singbox.TunName, planeBin, fakeBin)}, nil
		},
		DataPlane:        &dataPlane{PolicyFiles: singbox.PolicyFiles{Dir: filepath.Join(pl.dir, "run")}},
		RemoveProtection: pl.filters.RemoveAll,
		Routes:           &fake.Routes{},
		Verify: func(_ context.Context, x engine.Exit) error {
			pl.mu.Lock()
			defer pl.mu.Unlock()
			pl.checked = append(pl.checked, x)
			return nil
		},
		Publish:        server.Publish,
		ConnectTimeout: 5 * time.Second,
		Pause:          func(int) time.Duration { return 50 * time.Millisecond },
		Log:            log,
	})
	settings := &store.SettingsRepo{Store: st}
	ipc.RegisterSession(router, mgr)
	ipc.RegisterPolicy(router, policies, mgr.PolicyChanged)
	ipc.RegisterProfile(router, profiles, mgr.PolicyChanged)
	ipc.RegisterSettings(router, settings, func(bool) error { return nil }, func(bool) error { return nil })
	ipc.RegisterLogs(router, func() (string, error) { return logging.Export(filepath.Join(pl.dir, "logs"), 3<<20) })

	name := fmt.Sprintf(`\\.\pipe\Splitway-integration-%d`, time.Now().UnixNano())
	l, err := ipc.Listen(name)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go server.Serve(ctx, l) //nolint:errcheck
	c, err := ipc.Dial(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	s := &service{client: c, mgr: mgr, stop: cancel, logs: logs}
	t.Cleanup(func() { s.shutdown(false) })
	return s
}

// shutdown ends the service. crashed skips the orderly disconnect, as a killed process would;
// the abandoned session is torn down only by the test cleanup.
func (s *service) shutdown(crashed bool) {
	_ = s.client.Close()
	s.stop()
	if !crashed {
		_ = s.mgr.Disconnect()
	}
	_ = s.logs.Close()
}

func (s *service) call(t *testing.T, method string, params, result any) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.client.Call(ctx, method, params, result); err != nil {
		t.Fatalf("%s: %v", method, err)
	}
}

func (s *service) waitState(t *testing.T, want session.State, within time.Duration) session.Status {
	t.Helper()
	return s.waitFor(t, string(want), within, func(st session.Status) bool { return st.State == want })
}

func (s *service) waitFor(t *testing.T, want string, within time.Duration, ok func(session.Status) bool) session.Status {
	t.Helper()
	var st session.Status
	for deadline := time.Now().Add(within); ; time.Sleep(10 * time.Millisecond) {
		s.call(t, "session.status", nil, &st)
		if ok(st) {
			return st
		}
		if time.Now().After(deadline) {
			t.Fatalf("state %s (error %+v), want %s within %s", st.State, st.LastError, want, within)
		}
	}
}

func (s *service) importProfile(t *testing.T, pl *platform, file, mode string, killSwitch bool) profile.Profile {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("../testdata/profiles/valid", file))
	if err != nil {
		t.Fatal(err)
	}
	var r ipc.ProfileResult
	s.call(t, "profile.import", ipc.ProfileImportParams{Content: string(b), SourceName: file}, &r)
	if killSwitch {
		s.call(t, "profile.update", ipc.ProfileUpdateParams{ID: r.Profile.ID, KillSwitch: &killSwitch}, &r)
	}
	p := r.Profile
	pl.mu.Lock()
	pl.modes[p.ID] = mode
	pl.mu.Unlock()
	return p
}

func TestServiceConnectFailDisconnectRecover(t *testing.T) {
	pl := &platform{dir: t.TempDir(), filters: &fake.Filters{}, modes: map[string]string{}}
	svc := startService(t, pl)
	awg := svc.importProfile(t, pl, "awg-basic.conf", "start-ok", true)
	ovpn := svc.importProfile(t, pl, "ovpn-userpass.ovpn", "start-ok", false)
	bad := svc.importProfile(t, pl, "ovpn-cert.ovpn", "fail-auth", false)

	// Connect each protocol and measure the time to Connected (SC-007).
	for _, p := range []profile.Profile{awg, ovpn} {
		start := time.Now()
		svc.call(t, "session.connect", ipc.ConnectParams{ProfileID: p.ID}, nil)
		st := svc.waitState(t, session.Connected, connectBudget)
		took := time.Since(start)
		t.Logf("SC-007 connect time, %s on the fake engine: %s", p.Protocol, took.Round(time.Millisecond))
		if took > connectBudget || st.ProfileID != p.ID {
			t.Fatalf("%s: connected to %q after %s", p.Protocol, st.ProfileID, took)
		}
		svc.call(t, "session.disconnect", nil, nil)
		svc.waitState(t, session.Disconnected, 5*time.Second)
		if on, _ := pl.filters.Installed(); on {
			t.Fatalf("%s: filters left after disconnect", p.Protocol)
		}
	}

	// A rejected login fails with a specific error and leaves nothing behind (FR-017).
	svc.call(t, "session.connect", ipc.ConnectParams{ProfileID: bad.ID}, nil)
	st := svc.waitFor(t, "lastError", connectBudget, func(st session.Status) bool { return st.LastError != nil })
	if st.LastError.Code != "AUTH_FAILED" || st.State == session.Connected {
		t.Fatalf("state %s, lastError %+v; want AUTH_FAILED", st.State, st.LastError)
	}
	svc.waitState(t, session.Disconnected, 5*time.Second) // Failed is transient
	if on, _ := pl.filters.Installed(); on {
		t.Fatal("filters left after a failed connect")
	}

	// The service is killed while connected with the kill switch: its filters stay (no leak) ...
	svc.call(t, "session.connect", ipc.ConnectParams{ProfileID: awg.ID}, nil)
	svc.waitState(t, session.Connected, connectBudget)
	if on, _ := pl.filters.Installed(); !on {
		t.Fatal("kill switch filters missing while connected")
	}
	svc.shutdown(true)
	if on, _ := pl.filters.Installed(); !on {
		t.Fatal("kill switch filters must outlive a crashed service (FR-018)")
	}
	// ... and the restarted service removes them at start and connects again.
	svc = startService(t, pl)
	if on, _ := pl.filters.Installed(); on {
		t.Fatal("restart recovery left the filters")
	}
	svc.waitState(t, session.Disconnected, time.Second)
	svc.call(t, "session.connect", ipc.ConnectParams{ProfileID: ovpn.ID}, nil)
	svc.waitState(t, session.Connected, connectBudget)
	svc.call(t, "session.disconnect", nil, nil)
	svc.waitState(t, session.Disconnected, 5*time.Second)

	var exported ipc.LogsExportResult
	svc.call(t, "logs.export", nil, &exported)
	if !strings.Contains(exported.Content, "=== vpnsvc.log ===") {
		t.Fatalf("logs.export has no service log:\n%s", exported.Content)
	}
	svc.shutdown(false)
	assertNoSecrets(t, pl.dir, exported.Content)
}

// A proxy profile (003 US10) connects with the kill switch through its sing-box outbound: the
// kill switch lets only sing-box through, there is no exit route, and the exit checked before
// Connected is the outbound with the 1.1.1.1 resolver.
func TestServiceProxyExit(t *testing.T) {
	pl := &platform{dir: t.TempDir(), filters: &fake.Filters{}, modes: map[string]string{}}
	svc := startService(t, pl)
	b, err := os.ReadFile("../testdata/sharelinks/valid/vless-tls-ws.txt")
	if err != nil {
		t.Fatal(err)
	}
	var r ipc.ProfileResult
	svc.call(t, "profile.import", ipc.ProfileImportParams{Content: string(b), SourceName: "link.txt"}, &r)
	on := true
	svc.call(t, "profile.update", ipc.ProfileUpdateParams{ID: r.Profile.ID, KillSwitch: &on}, &r)
	if r.Profile.Protocol != profile.VLESS || r.Profile.Name != "WS" {
		t.Fatalf("imported %s %q", r.Profile.Protocol, r.Profile.Name)
	}
	pl.mu.Lock()
	pl.modes[r.Profile.ID] = "proxy"
	pl.mu.Unlock()

	svc.call(t, "session.connect", ipc.ConnectParams{ProfileID: r.Profile.ID}, nil)
	svc.waitState(t, session.Connected, connectBudget)
	sidecars := 0
	for _, f := range pl.filters.List() {
		if strings.HasPrefix(f.Name, "permit sidecar") {
			sidecars++
			if f.AppPath != `C:\engines\sing-box.exe` {
				t.Errorf("sidecar %q, want only sing-box", f.AppPath)
			}
		}
	}
	if sidecars != 2 { // IPv4 and IPv6
		t.Errorf("%d sidecar permits, want sing-box for IPv4 and IPv6", sidecars)
	}
	pl.mu.Lock()
	x := pl.checked[len(pl.checked)-1]
	pl.mu.Unlock()
	if len(x.Outbound) == 0 || x.Interface != "" || x.DNS[0] != singbox.ProxyDNS || x.ServerIPs[0] != netip.MustParseAddr("198.51.100.9") {
		t.Errorf("checked exit %+v", x)
	}
	svc.call(t, "session.disconnect", nil, nil)
	svc.waitState(t, session.Disconnected, 5*time.Second)
	if on, _ := pl.filters.Installed(); on {
		t.Fatal("filters left after disconnect")
	}
	var exported ipc.LogsExportResult
	svc.call(t, "logs.export", nil, &exported)
	svc.shutdown(false)
	assertNoSecrets(t, pl.dir, exported.Content)
}

// secretValues are the credentials and keys in the imported sample profiles.
var secretValues = []string{
	"4w5DM2mWFLx1V0+cm8O1VQuDcKbp3WNQOX1zRf06c/o=", // awg-basic PrivateKey
	"s3cr3t-pass",                          // ovpn-userpass password
	"fedcba9876543210fedcba9876543210",     // ovpn-userpass tls-auth key
	"3f1c2a8e-1111-2222-3333-444455556666", // share-link samples' user id
}

var secretShapes = regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----|OpenVPN Static key`)

// assertNoSecrets greps profile storage, the logs, and the exported logs for plain-text keys
// and passwords (FR-019, FR-020, SC-008).
func assertNoSecrets(t *testing.T, dir, exported string) {
	t.Helper()
	check := func(where, text string) {
		for _, v := range secretValues {
			if strings.Contains(text, v) {
				t.Errorf("%s contains the secret %q", where, v)
			}
		}
		if m := secretShapes.FindString(text); m != "" {
			t.Errorf("%s contains %q", where, m)
		}
	}
	check("logs.export", exported)
	files := 0
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p) // #nosec G304 -- test temp dir
		if err != nil {
			return err
		}
		files++
		check(p, string(b))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files < 3 {
		t.Fatalf("scanned only %d files; storage or logs missing", files)
	}
}
