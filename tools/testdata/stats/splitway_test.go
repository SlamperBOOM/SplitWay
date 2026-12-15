package v2rayapi

import (
	"bytes"
	"strings"
	"testing"

	"github.com/sagernet/sing-box/option"
)

func TestPrivateTransport(t *testing.T) {
	const request = "SWSTATS/1 0123456789abcdef0123456789abcdef"
	options := option.V2RayAPIOptions{Listen: "splitway-stdio", Stats: &option.V2RayStatsServiceOptions{Enabled: true, Outbounds: []string{"vpn"}}}
	for _, diagnostic := range []bool{false, true} {
		suffix := ""
		if diagnostic {
			options.Stats.Outbounds = append(options.Stats.Outbounds, "bypass")
			suffix = " 0 0"
		}
		srv, err := NewServer(nil, options)
		if err != nil {
			t.Fatal(err)
		}
		s := srv.(*Server)
		run := func(want string) {
			var out bytes.Buffer
			s.serve(t.Context(), strings.NewReader("reset\r\nSWSTATS/1 invalid\n"+request+"\r\n"), &out)
			if got := out.String(); got != request+want+suffix+"\n" {
				t.Fatalf("got %q", got)
			}
		}
		run(" 0 0")
		s.statsService.loadOrCreateCounter("outbound>>>vpn>>>traffic>>>uplink").Add(11)
		s.statsService.loadOrCreateCounter("outbound>>>vpn>>>traffic>>>downlink").Add(23)
		run(" 11 23")
		run(" 11 23")
	}
	options.Listen = "127.0.0.1:8080"
	if _, err := NewServer(nil, options); err == nil {
		t.Fatal("unprotected listener accepted")
	}
}
