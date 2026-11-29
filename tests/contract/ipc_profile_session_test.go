package contract

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"customvpnclient/internal/ipc"
	"customvpnclient/internal/policy"
	"customvpnclient/internal/profile"
	"customvpnclient/internal/session"
	"customvpnclient/internal/store"
)

type xorProtector struct{}

func (xorProtector) Protect(b []byte) ([]byte, error)   { return xor(b), nil }
func (xorProtector) Unprotect(b []byte) ([]byte, error) { return xor(b), nil }
func xor(b []byte) []byte {
	o := make([]byte, len(b))
	for i := range b {
		o[i] = b[i] ^ 0x77
	}
	return o
}

// profileClient starts a real pipe server with the profile handlers over a temp store.
func profileClient(t *testing.T) (*ipc.Client, *atomic.Int32) {
	t.Helper()
	dir := t.TempDir()
	st := store.New(dir)
	pol := &policy.Repo{Store: st}
	repo := &profile.Repo{Store: st, Secrets: &store.Secrets{Dir: filepath.Join(dir, "secrets"), P: xorProtector{}}, DefaultPolicy: pol.EnsureDefault,
		PolicyExists: func(id string) bool { _, err := pol.Get(id); return err == nil }}
	var changes atomic.Int32
	r := ipc.NewRouter()
	ipc.RegisterProfile(r, repo, func() { changes.Add(1) })
	name := fmt.Sprintf(`\\.\pipe\CustomVPNClient-contract-%d`, time.Now().UnixNano())
	l, err := ipc.Listen(name)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go ipc.NewServer(r).Serve(ctx, l) //nolint:errcheck
	c, err := ipc.Dial(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c, &changes
}

func sample(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("../testdata/profiles", name))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if rest, ok := strings.CutPrefix(s, "# expect: "); ok {
		_, s, _ = strings.Cut(rest, "\n")
	}
	return s
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var ie *ipc.Error
	if !errors.As(err, &ie) || ie.Code != code {
		t.Fatalf("err = %v, want %s", err, code)
	}
}

func TestIPCProfileMethods(t *testing.T) {
	c, changes := profileClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	content := sample(t, "valid/awg31-amnezia.conf")
	var raw json.RawMessage
	if err := c.Call(ctx, "profile.import", map[string]string{"content": content, "sourceName": "Home.conf"}, &raw); err != nil {
		t.Fatal(err)
	}
	for _, secretLine := range []string{"PrivateKey", "PresharedKey", "HeaderProtectionKey"} {
		for _, l := range strings.Split(content, "\n") {
			if k, v, ok := strings.Cut(l, " = "); ok && k == secretLine && strings.Contains(string(raw), v) {
				t.Fatalf("%s value returned over IPC", secretLine)
			}
		}
	}
	var imported ipc.ProfileResult
	_ = json.Unmarshal(raw, &imported)
	p := imported.Profile
	if p.Name != "Home" || p.Protocol != profile.AmneziaWG || p.PolicyID == "" {
		t.Fatalf("imported %+v", p)
	}

	var list []profile.Profile
	if err := c.Call(ctx, "profile.list", nil, &list); err != nil || len(list) != 1 {
		t.Fatalf("list = %v, %v", list, err)
	}

	err := c.Call(ctx, "profile.import", map[string]string{"content": sample(t, "invalid/ovpn-script-up.ovpn")}, nil)
	wantCode(t, err, ipc.CodeProfileInvalid)
	if !strings.Contains(err.Error(), `unsupported directive "up"`) {
		t.Fatalf("error not specific: %v", err)
	}
	if err := c.Call(ctx, "profile.list", nil, &list); err != nil || len(list) != 1 {
		t.Fatalf("failed import stored something: %d profiles", len(list))
	}

	var second ipc.ProfileResult
	_ = c.Call(ctx, "profile.import", map[string]string{"content": sample(t, "valid/ovpn-cert.ovpn"), "sourceName": "Work.ovpn"}, &second)
	wantCode(t, c.Call(ctx, "profile.update", map[string]any{"id": second.Profile.ID, "name": "home"}, nil), ipc.CodeProfileDuplicate)

	var upd ipc.ProfileResult
	if err := c.Call(ctx, "profile.update", map[string]any{"id": p.ID, "name": "Office", "killSwitch": false}, &upd); err != nil {
		t.Fatal(err)
	}
	if upd.Profile.Name != "Office" || upd.Profile.KillSwitch {
		t.Fatalf("update = %+v", upd.Profile)
	}
	if changes.Load() != 1 {
		t.Errorf("update notified the session %d times, want 1", changes.Load())
	}
	wantCode(t, c.Call(ctx, "profile.update", map[string]any{"id": p.ID, "policyId": "missing"}, nil), ipc.CodeProfileInvalid)
	if err := c.Call(ctx, "profile.update", map[string]any{"id": p.ID, "policyId": p.PolicyID}, &upd); err != nil {
		t.Fatal(err)
	}
	wantCode(t, c.Call(ctx, "profile.update", map[string]any{"id": p.ID, "settings": map[string]any{}}, nil), ipc.CodeProfileInvalid)

	if err := c.Call(ctx, "profile.delete", map[string]string{"id": p.ID}, nil); err != nil {
		t.Fatal(err)
	}
	wantCode(t, c.Call(ctx, "profile.delete", map[string]string{"id": p.ID}, nil), ipc.CodeNotFound)
}

func TestIPCProfileBadRequests(t *testing.T) {
	c, _ := profileClient(t)
	for name, tc := range map[string]struct {
		method string
		params any
	}{
		"unknown field":  {"profile.import", map[string]any{"content": "x", "path": `C:\x`}},
		"wrong type":     {"profile.import", map[string]any{"content": 5}},
		"missing field":  {"profile.import", map[string]any{}},
		"missing id":     {"profile.delete", map[string]any{}},
		"list with args": {"profile.list", map[string]any{"x": 1}},
		"oversized":      {"profile.import", map[string]any{"content": strings.Repeat("a", ipc.MaxMessageSize)}},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			wantCode(t, c.Call(ctx, tc.method, tc.params, nil), ipc.CodeBadRequest)
		})
	}
}

// stubSession records calls; the manager's behaviour has its own tests in internal/session.
type stubSession struct {
	connected string
	disc      int
	cancels   int
}

func (s *stubSession) Connect(id string) error {
	if id != "known" {
		return profile.ErrNotFound
	}
	s.connected = id
	return nil
}
func (s *stubSession) Disconnect() error      { s.disc++; return nil }
func (s *stubSession) CancelReconnect() error { s.cancels++; return nil }
func (s *stubSession) Status() session.Status {
	return session.Status{State: session.Connected, ProfileID: s.connected, BytesDown: 42}
}

func TestIPCSessionMethodsAndEvents(t *testing.T) {
	stub := &stubSession{}
	r := ipc.NewRouter()
	ipc.RegisterSession(r, stub)
	name := fmt.Sprintf(`\\.\pipe\CustomVPNClient-session-%d`, time.Now().UnixNano())
	l, err := ipc.Listen(name)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	srv := ipc.NewServer(r)
	go srv.Serve(ctx, l) //nolint:errcheck
	c, err := ipc.Dial(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	if err := c.Call(ctx, "session.connect", map[string]string{"profileId": "known"}, nil); err != nil || stub.connected != "known" {
		t.Fatalf("connect: %v", err)
	}
	wantCode(t, c.Call(ctx, "session.connect", map[string]string{"profileId": "nope"}, nil), ipc.CodeNotFound)
	wantCode(t, c.Call(ctx, "session.connect", map[string]any{}, nil), ipc.CodeBadRequest)
	wantCode(t, c.Call(ctx, "session.connect", map[string]any{"profileId": "known", "force": true}, nil), ipc.CodeBadRequest)
	var st session.Status
	if err := c.Call(ctx, "session.status", nil, &st); err != nil || st.State != session.Connected || st.BytesDown != 42 {
		t.Fatalf("status %+v %v", st, err)
	}
	if err := c.Call(ctx, "session.disconnect", nil, nil); err != nil || stub.disc != 1 {
		t.Fatalf("disconnect: %v", err)
	}
	if err := c.Call(ctx, "session.cancelReconnect", nil, nil); err != nil || stub.cancels != 1 {
		t.Fatalf("cancelReconnect: %v", err)
	}
	wantCode(t, c.Call(ctx, "session.cancelReconnect", map[string]any{"now": true}, nil), ipc.CodeBadRequest)

	// Events published by the manager reach every client, in order.
	srv.Publish("session.state", session.StateEvent{State: session.Connecting, ProfileID: "known"})
	srv.Publish("session.state", session.StateEvent{State: session.Connected, ProfileID: "known"})
	srv.Publish("session.traffic", session.TrafficEvent{BytesUp: 1, BytesDown: 2})
	var got []string
	for len(got) < 3 {
		select {
		case e := <-c.Events():
			got = append(got, e.Name+":"+string(e.Data))
		case <-ctx.Done():
			t.Fatalf("events %v", got)
		}
	}
	if !strings.Contains(got[0], `"Connecting"`) || !strings.Contains(got[1], `"Connected"`) || !strings.Contains(got[2], `"bytesDown":2`) {
		t.Fatalf("events %v", got)
	}
}
