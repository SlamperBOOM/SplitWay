//go:build windows

package ipc

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"

	"splitway/internal/backup"
	"splitway/internal/policy"
	"splitway/internal/profile"
	"splitway/internal/store"
)

func startServer(t *testing.T) (*Server, string) {
	t.Helper()
	name := fmt.Sprintf(`\\.\pipe\Splitway-test-%d`, time.Now().UnixNano())
	l, err := Listen(name)
	if err != nil {
		t.Fatal(err)
	}
	s := NewServer(testRouter())
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go s.Serve(ctx, l) //nolint:errcheck
	return s, name
}

func TestPipeHelloAndEvents(t *testing.T) {
	s, name := startServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := Dial(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	var res HelloResult
	if err := c.Call(ctx, "hello", HelloParams{ClientVersion: "t"}, &res); err != nil {
		t.Fatal(err)
	}
	if res.Protocol != ProtocolVersion {
		t.Fatalf("hello = %+v", res)
	}
	err = c.Call(ctx, "nope", nil, nil)
	if ie, ok := err.(*Error); !ok || ie.Code != CodeBadRequest {
		t.Fatalf("unknown method err = %v", err)
	}

	s.Publish("session.state", map[string]string{"state": "Connected"})
	select {
	case e := <-c.Events():
		if e.Name != "session.state" || !strings.Contains(string(e.Data), "Connected") {
			t.Fatalf("event %+v", e)
		}
	case <-ctx.Done():
		t.Fatal("no event")
	}
}

func TestPipeOversizedKeepsConnection(t *testing.T) {
	_, name := startServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := winio.DialPipeContext(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	go func() {
		_, _ = conn.Write([]byte(strings.Repeat("a", MaxMessageSize+10) + "\n"))
		_, _ = conn.Write([]byte(`{"v":1,"id":"ok","method":"hello","params":{"clientVersion":"1"}}` + "\n"))
	}()
	r := bufio.NewReader(conn)
	var codes []string
	for range 2 {
		line, err := r.ReadBytes('\n')
		if err != nil {
			t.Fatal(err)
		}
		var m wireMsg
		_ = json.Unmarshal(line, &m)
		if m.Error != nil {
			codes = append(codes, m.Error.Code)
		} else {
			codes = append(codes, m.ID)
		}
	}
	if codes[0] != CodeBadRequest || codes[1] != "ok" {
		t.Fatalf("got %v", codes)
	}
}

func TestSlowSubscriberDoesNotBlockDisconnect(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	r := testRouter()
	s := NewServer(r)
	Register(r, "session.disconnect", func(context.Context, Empty) (Empty, error) {
		s.Publish("session.state", "Disconnected")
		return Empty{}, nil
	})
	// net.Pipe has no buffering. Once hello completes, the first client
	// deliberately stops reading and any synchronous broadcast would block.
	connect := func() (net.Conn, *bufio.Reader) {
		server, c := net.Pipe()
		t.Cleanup(func() { _ = c.Close() })
		go s.handle(ctx, server)
		if err := c.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
			t.Fatal(err)
		}
		if _, err := fmt.Fprintln(c, `{"v":1,"id":"1","method":"hello","params":{"clientVersion":"test"}}`); err != nil {
			t.Fatal(err)
		}
		reader := bufio.NewReader(c)
		if _, err := reader.ReadString('\n'); err != nil {
			t.Fatal(err)
		}
		return c, reader
	}
	connect()
	c, reader := connect()
	if _, err := fmt.Fprintln(c, `{"v":1,"id":"2","method":"session.disconnect"}`); err != nil {
		t.Fatal(err)
	}
	var reply, state bool
	for range 2 {
		line, err := reader.ReadBytes('\n')
		if err != nil {
			t.Fatal(err)
		}
		var m wireMsg
		if err := json.Unmarshal(line, &m); err != nil {
			t.Fatal(err)
		}
		reply = reply || (m.ID == "2" && m.Error == nil)
		state = state || (m.Event == "session.state" && string(m.Data) == `"Disconnected"`)
	}
	if !reply || !state {
		t.Fatal("healthy client missed disconnect or state change")
	}
}

func TestBoundedEventQueue(t *testing.T) {
	s := NewServer(testRouter())
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	sc := &serverConn{wake: make(chan struct{}, 1), cancel: cancel}
	s.conns[sc] = struct{}{}
	for i := 0; i <= 1000; i++ {
		s.Publish("session.traffic", i)
	}
	if len(sc.queue) != 1 || !strings.Contains(string(sc.queue[0].line), `"data":1000`) {
		t.Fatal("traffic not coalesced to last sample")
	}
	for i := 0; i <= eventLimit; i++ {
		s.Publish("session.state", i)
	}
	if ctx.Err() == nil || len(sc.queue) > eventLimit {
		t.Fatal("saturated client not dropped")
	}
}

func TestMachineBackupAuthorization(t *testing.T) {
	for _, tc := range []struct {
		name  string
		who   Identity
		err   error
		allow bool
	}{
		{"standard", Identity{SID: "S-1-5-21-1-1-1-1001"}, nil, false},
		{"unknown", Identity{Administrator: true}, nil, false},
		{"failed check", Identity{SID: "S-1-5-21-1-1-1-1002", Administrator: true}, windows.ERROR_ACCESS_DENIED, false},
		{"administrator", Identity{SID: "S-1-5-21-1-1-1-1002", Administrator: true}, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var repos backup.Repos // denied requests must never touch these repositories
			if tc.allow {
				dir := t.TempDir()
				st := store.New(dir)
				secrets := &store.Secrets{Dir: filepath.Join(dir, "secrets")}
				repos = backup.Repos{
					Profiles: &profile.Repo{Store: st, Secrets: secrets}, Secrets: secrets,
					Policies: &policy.Repo{Store: st}, Settings: &store.SettingsRepo{Store: st},
				}
			}
			s := NewServer(NewRouter())
			RegisterBackup(s.Router, repos, "test", func() error { return nil })
			a, b := net.Pipe()
			s.Identify = func(conn net.Conn) (Identity, error) {
				if conn != a {
					return Identity{}, windows.ERROR_INVALID_HANDLE
				}
				return tc.who, tc.err
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			go s.handle(ctx, a)
			c := newClient(b)
			defer c.Close()
			var result BackupExportResult
			err := c.Call(ctx, "backup.export", BackupExportParams{Password: "correct horse battery"}, &result)
			if tc.allow {
				if err != nil || result.Content == "" {
					t.Fatalf("elevated export failed: %v", err)
				}
				return
			}
			if ie, ok := err.(*Error); !ok || ie.Code != CodeInsufficientRights || result.Content != "" {
				t.Fatalf("denied export: %v", err)
			}
		})
	}
}

func TestVerifyService(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	const expected = 42
	for _, tc := range []struct {
		pid     uint32
		failure error
		allow   bool
	}{{expected, nil, true}, {0, nil, false}, {expected + 1, nil, false}, {expected, windows.ERROR_ACCESS_DENIED, false}} {
		err := verifyService(a, func() (uint32, error) { return expected, nil }, func(c net.Conn) (uint32, error) {
			if c != a {
				t.Fatal("wrong connection")
			}
			return tc.pid, tc.failure
		})
		if (err == nil) != tc.allow {
			t.Fatalf("pid %d: unexpected result: %v", tc.pid, err)
		}
	}
}

func TestPipeIdentity(t *testing.T) {
	name := fmt.Sprintf(`\\.\pipe\Splitway-user-%d`, time.Now().UnixNano())
	l, err := Listen(name)
	if err != nil {
		t.Fatal(err)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	s := NewServer(NewRouter())
	Register(s.Router, "test.identity", func(ctx context.Context, _ Empty) (bool, error) {
		return caller(ctx).SID == user.User.Sid.String(), nil
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	go s.Serve(ctx, l) //nolint:errcheck
	c, err := DialService(ctx, name, func() (uint32, error) { return windows.GetCurrentProcessId(), nil })
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var same bool
	if err := c.Call(ctx, "test.identity", nil, &same); err != nil || !same {
		t.Fatalf("pipe caller does not match Windows user: %v", err)
	}
}

func TestFullClientEventQueueForcesResync(t *testing.T) {
	server, peer := net.Pipe()
	defer server.Close()
	client := newClient(peer)
	defer client.Close()
	if err := server.SetWriteDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	for i := 0; i <= cap(client.events); i++ {
		if _, err := fmt.Fprintln(server, `{"v":1,"event":"session.traffic","data":{}}`); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := fmt.Fprintln(server, `{"v":1,"event":"session.state","data":"Disconnected"}`); err != nil {
		t.Fatal(err)
	}
	select {
	case <-client.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("client silently lost important state")
	}
}
