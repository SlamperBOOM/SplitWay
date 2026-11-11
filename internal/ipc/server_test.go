package ipc

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Microsoft/go-winio"
)

func startServer(t *testing.T) (*Server, string) {
	t.Helper()
	name := fmt.Sprintf(`\\.\pipe\CustomVPNClient-test-%d`, time.Now().UnixNano())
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
