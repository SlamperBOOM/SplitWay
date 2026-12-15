package singbox

import (
	"bufio"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

func TestProxyStats(t *testing.T) {
	done := make(chan struct{})
	defer close(done)
	r, w := io.Pipe()
	defer r.Close()
	client := newStatsReader(w, done)
	sc := bufio.NewScanner(r)

	const prefix = "SWSTATS/1 "
	for _, tc := range []struct {
		payload  string
		up, down uint64
		ok       bool
	}{
		{"0 0", 0, 0, true},
		{"5209 1813", 5209, 1813, true},
		{"1", 0, 0, false},
		{"1 2 3 4", 0, 0, false},
		{"1 -1", 0, 0, false},
		{"9223372036854775808 1", 0, 0, false},
		{"password 2", 0, 0, false},
	} {
		t.Run(tc.payload, func(t *testing.T) {
			finished := make(chan struct{})
			go func() {
				defer close(finished)
				if !sc.Scan() || !strings.HasPrefix(sc.Text(), prefix) || len(sc.Text()) != len(prefix)+32 {
					t.Error("missing stats request")
					return
				}
				client.receive("SWSTATS/1 00000000000000000000000000000000 10 20")
				client.receive(sc.Text() + " " + tc.payload)
			}()
			up, down, err := client.read(t.Context())
			<-finished
			if up != tc.up || down != tc.down || (err == nil) != tc.ok {
				t.Fatalf("got %d %d %v", up, down, err)
			}
			if err != nil && strings.Contains(err.Error(), "password") {
				t.Fatal("returned reply content in error")
			}
		})
	}
}

type statsWriter func(string)

func (w statsWriter) Write(b []byte) (int, error) {
	w(strings.TrimSuffix(string(b), "\n"))
	return len(b), nil
}

func TestProxyStatsStalledWriter(t *testing.T) {
	done := make(chan struct{})
	defer close(done)
	requests := make(chan string)
	writer := statsWriter(func(line string) {
		select {
		case requests <- line:
		case <-done:
		}
	})
	client := newStatsReader(writer, done)
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, _, err := client.read(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("stalled write returned %v", err)
	}
	ctx, cancel = context.WithCancel(t.Context())
	cancel()
	if _, _, err := client.read(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled read returned %v", err)
	}
	select {
	case line := <-requests:
		client.receive(line + " 77 99")
	case <-time.After(time.Second):
		t.Fatal("first write never arrived")
	}
	go func() {
		select {
		case line := <-requests:
			client.receive(line + " 3 4")
		case <-done:
		}
	}()
	if up, down, err := client.read(t.Context()); err != nil || up != 3 || down != 4 {
		t.Fatalf("after recovery got %d %d %v", up, down, err)
	}
}

func TestProxyStatsProcessExit(t *testing.T) {
	done := make(chan struct{})
	r, w := io.Pipe()
	defer r.Close()
	client := newStatsReader(w, done)
	go func() {
		_, _ = bufio.NewReader(r).ReadString('\n')
		close(done)
	}()
	if _, _, err := client.read(t.Context()); err == nil || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected interruption on exit, got %v", err)
	}
}

func TestProxyStatsNoReply(t *testing.T) {
	done := make(chan struct{})
	defer close(done)
	client := newStatsReader(io.Discard, done)
	if _, _, err := client.read(t.Context()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("missing response returned %v", err)
	}
}
