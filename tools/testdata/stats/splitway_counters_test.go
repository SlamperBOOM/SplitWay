package v2rayapi_test

import (
	"net"
	"runtime/debug"
	"testing"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/trafficcontrol"
	"github.com/sagernet/sing-box/experimental/v2rayapi"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/common/buf"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

type outbound struct {
	adapter.Outbound
	tag string
}

func (o outbound) Tag() string  { return o.tag }
func (o outbound) Type() string { return "direct" }

type stream struct{ net.Conn }

func (stream) Read(p []byte) (int, error)  { return len(p), nil }
func (stream) Write(p []byte) (int, error) { return len(p), nil }
func (stream) Close() error                { return nil }

type datagrams struct{ N.PacketConn }

func (datagrams) ReadPacket(b *buf.Buffer) (M.Socksaddr, error) {
	b.Extend(11)
	return M.Socksaddr{}, nil
}
func (datagrams) WritePacket(b *buf.Buffer, _ M.Socksaddr) error { b.Release(); return nil }
func (datagrams) Close() error                                   { return nil }

// Exercise the real v1.14.4 trackers with synthetic I/O, independently of
// the network transport. Only the first two (evicted) flows change tag.
func TestCounterEviction(t *testing.T) {
	// Keep GC-driven Manager.Clear from truncating history before eviction.
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	for _, first := range []string{"vpn", "bypass"} {
		t.Run(first, func(t *testing.T) {
			ctx := t.Context()
			scope := adapter.NewScope(ctx, nil)
			defer scope.Close()
			m := trafficcontrol.NewManager()
			if err := m.Start(adapter.StartStateInitialize, scope); err != nil {
				t.Fatal(err)
			}
			vs := v2rayapi.NewStatsService(option.V2RayStatsServiceOptions{Enabled: true, Outbounds: []string{"vpn", "bypass"}})
			query := func(tag string) [2]int64 {
				t.Helper()
				prefix := "outbound>>>" + tag + ">>>traffic>>>"
				res, err := vs.QueryStats(ctx, &v2rayapi.QueryStatsRequest{Patterns: []string{prefix}})
				if err != nil {
					t.Fatal(err)
				}
				var bytes [2]int64
				for _, s := range res.Stat {
					switch s.Name {
					case prefix + "uplink":
						bytes[0] = s.Value
					case prefix + "downlink":
						bytes[1] = s.Value
					default:
						t.Fatal("unexpected counter", s.Name)
					}
				}
				return bytes
			}
			if query("vpn") != [2]int64{} {
				t.Fatal("unexpected initial values")
			}
			for i := 0; i < 1002; i++ {
				tag := "bypass"
				if i < 2 {
					tag = first
				} else if i%4 < 2 {
					tag = "vpn"
				}
				ob := outbound{tag: tag}
				metadata := adapter.InboundContext{OutboundChain: []adapter.Outbound{ob}}
				if i%2 == 0 {
					c := m.RoutedConnection(ctx, stream{}, metadata, nil, ob)
					c = vs.RoutedConnection(ctx, c, metadata, nil, ob)
					if n, err := c.Read(make([]byte, 17)); err != nil || n != 17 {
						t.Fatal(n, err)
					}
					if n, err := c.Write(make([]byte, 23)); err != nil || n != 23 {
						t.Fatal(n, err)
					}
					if err := c.Close(); err != nil {
						t.Fatal(err)
					}
				} else {
					c := m.RoutedPacketConnection(ctx, datagrams{}, metadata, nil, ob)
					c = vs.RoutedPacketConnection(ctx, c, metadata, nil, ob)
					b := buf.New()
					if _, err := c.ReadPacket(b); err != nil || b.Len() != 11 {
						t.Fatal(b.Len(), err)
					}
					b.Extend(2)
					if err := c.WritePacket(b, M.Socksaddr{}); err != nil {
						t.Fatal(err)
					}
					if err := c.Close(); err != nil {
						t.Fatal(err)
					}
				}
			}
			u, d := m.Total()
			var retained [2]int64
			hist := m.ClosedConnections()
			for _, c := range hist {
				if c.Outbound == "vpn" {
					retained[0] += c.Upload.Load()
					retained[1] += c.Download.Load()
				}
			}
			vpn, bypass := query("vpn"), query("bypass")
			t.Logf("global=%d/%d active=%d retained=%d retained(vpn)=%v V2Ray(vpn)=%v V2Ray(bypass)=%v", u, d, m.ConnectionsLen(), len(hist), retained, vpn, bypass)
			if m.ConnectionsLen() != 0 || len(hist) != 1000 || u != 501*28 || d != 501*36 || retained != [2]int64{7000, 9000} {
				t.Fatal("unexpected history")
			}
			m.Clear()
			if up, down := m.Total(); up != u || down != d || len(m.ClosedConnections()) != 0 {
				t.Fatal("unexpected totals after Clear")
			}
			expectedVPN, expectedBypass := [2]int64{7028, 9036}, [2]int64{7000, 9000}
			if first == "bypass" {
				expectedVPN, expectedBypass = expectedBypass, expectedVPN
			}
			if vpn != expectedVPN || bypass != expectedBypass || query("vpn") != vpn || query("bypass") != bypass {
				t.Fatal("unexpected V2Ray totals")
			}
		})
	}
}
