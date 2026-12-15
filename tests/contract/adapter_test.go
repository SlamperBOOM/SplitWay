package contract

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"splitway/internal/engine"
	"splitway/internal/engine/fakeadapter"
	"splitway/internal/engine/sidecar"
	"splitway/internal/profile"
)

// fakeEngineBin is built once by TestMain.
var fakeEngineBin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "contract")
	if err != nil {
		panic(err)
	}
	fakeEngineBin = filepath.Join(dir, "fakeengine.exe")
	if out, err := exec.Command("go", "build", "-o", fakeEngineBin, "splitway/tests/fakeengine").CombinedOutput(); err != nil {
		panic(string(out))
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// adapterCase is one adapter under contract test. Scenario names a fake-engine behaviour; an
// adapter for a real engine maps it to a profile that provokes it (or skips it).
type adapterCase struct {
	name      string
	new       func() engine.Adapter
	profile   func(scenario string) (profile.Profile, bool)
	leftovers func(engine.Adapter) bool
}

func registry() []adapterCase {
	return []adapterCase{{
		name: "fake",
		new:  func() engine.Adapter { return fakeadapter.New(fakeEngineBin) },
		profile: func(scenario string) (profile.Profile, bool) {
			s, _ := json.Marshal(fakeadapter.Settings{Mode: scenario})
			return profile.Profile{Name: "fake", Settings: s}, true
		},
		leftovers: func(a engine.Adapter) bool { return a.(*fakeadapter.Adapter).Leftovers() },
	}}
}

func start(t *testing.T, c adapterCase, scenario string, timeout time.Duration) (engine.Adapter, error) {
	t.Helper()
	p, ok := c.profile(scenario)
	if !ok {
		t.Skipf("%s cannot provoke %s", c.name, scenario)
	}
	a := c.new()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if _, err := a.Prepare(ctx, p, nil); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	x, err := a.Start(ctx)
	if err == nil && x.Interface == "" && len(x.Outbound) == 0 {
		t.Fatal("Start returned an Exit with neither Interface nor Outbound")
	}
	return a, err
}

func waitEvent(t *testing.T, a engine.Adapter, kind engine.EventKind, within time.Duration) engine.Event {
	t.Helper()
	deadline := time.After(within)
	for {
		select {
		case e := <-a.Events():
			if e.Kind == kind {
				return e
			}
		case <-deadline:
			t.Fatalf("no event kind %d within %v", kind, within)
		}
	}
}

func noUpEvent(t *testing.T, a engine.Adapter) {
	t.Helper()
	for {
		select {
		case e := <-a.Events():
			if e.Kind == engine.StateChanged && e.Up {
				t.Fatal("StateChanged{Up} emitted for an exit that never became usable")
			}
		default:
			return
		}
	}
}

// Rule 1: typed start errors and no leftovers.
func TestAdapterStartErrors(t *testing.T) {
	for _, c := range registry() {
		t.Run(c.name, func(t *testing.T) {
			for _, tc := range []struct {
				scenario string
				code     engine.ErrorCode
			}{
				{"fail-auth", engine.AuthFailed},
				{"hang", engine.ServerUnreachable},
			} {
				t.Run(tc.scenario, func(t *testing.T) {
					a, err := start(t, c, tc.scenario, 2*time.Second)
					if got := engine.CodeOf(err); got != tc.code {
						t.Fatalf("Start error = %v, want code %s", err, tc.code)
					}
					if !errors.Is(err, &engine.Error{Code: tc.code}) {
						t.Fatal("errors.Is does not match typed error")
					}
					if c.leftovers(a) {
						t.Fatal("process left behind after failed Start")
					}
					noUpEvent(t, a)
				})
			}
		})
	}
}

// Rule 2: Stop is idempotent and finishes within 5 s even if the engine ignores termination.
func TestAdapterStop(t *testing.T) {
	for _, c := range registry() {
		t.Run(c.name, func(t *testing.T) {
			for _, scenario := range []string{"start-ok", "ignore-termination"} {
				t.Run(scenario, func(t *testing.T) {
					a, err := start(t, c, scenario, 5*time.Second)
					if err != nil {
						t.Fatalf("Start: %v", err)
					}
					begin := time.Now()
					if err := a.Stop(context.Background()); err != nil {
						t.Fatalf("Stop: %v", err)
					}
					if d := time.Since(begin); d > sidecar.StopTimeout+time.Second {
						t.Fatalf("Stop took %v", d)
					}
					if err := a.Stop(context.Background()); err != nil {
						t.Fatalf("second Stop: %v", err)
					}
					if c.leftovers(a) {
						t.Fatal("process alive after Stop")
					}
				})
			}
		})
	}
}

// Rule 3: Up only when usable, Down with a reason on unexpected drop, traffic reported.
func TestAdapterEvents(t *testing.T) {
	for _, c := range registry() {
		t.Run(c.name, func(t *testing.T) {
			t.Run("start-ok", func(t *testing.T) {
				a, err := start(t, c, "start-ok", 5*time.Second)
				if err != nil {
					t.Fatalf("Start: %v", err)
				}
				defer a.Stop(context.Background()) //nolint:errcheck
				if e := waitEvent(t, a, engine.StateChanged, time.Second); !e.Up {
					t.Fatal("first state event is not Up")
				}
				if e := waitEvent(t, a, engine.Traffic, 2*time.Second); e.BytesDown == 0 {
					t.Fatal("traffic event without counters")
				}
			})
			t.Run("exit-unexpectedly", func(t *testing.T) {
				a, err := start(t, c, "exit-unexpectedly", 5*time.Second)
				if err != nil {
					t.Fatalf("Start: %v", err)
				}
				defer a.Stop(context.Background())                //nolint:errcheck
				waitEvent(t, a, engine.StateChanged, time.Second) // Up
				e := waitEvent(t, a, engine.StateChanged, 3*time.Second)
				if e.Up || e.Reason == "" {
					t.Fatalf("drop event = %+v, want Down with reason", e)
				}
			})
		})
	}
}
