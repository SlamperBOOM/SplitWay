package windows

import (
	"context"
	"errors"
	"net/netip"
	"testing"
	"time"
)

func TestPingLoopback(t *testing.T) {
	for _, a := range []string{"127.0.0.1", "::1"} {
		rtt, err := Ping(context.Background(), netip.MustParseAddr(a), time.Second)
		if err != nil {
			t.Fatalf("%s: %v", a, err)
		}
		if rtt < 0 || rtt > 500*time.Millisecond {
			t.Errorf("%s: rtt %v", a, rtt)
		}
	}
}

// 192.0.2.0/24 (TEST-NET-1) is never routed: the probe times out.
func TestPingNoAnswer(t *testing.T) {
	start := time.Now()
	_, err := Ping(context.Background(), netip.MustParseAddr("192.0.2.1"), 300*time.Millisecond)
	if err == nil {
		t.Fatal("answer from TEST-NET-1")
	}
	if !errors.Is(err, ErrNoAnswer) {
		t.Fatalf("err %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("timeout not honoured: %v", time.Since(start))
	}
}
