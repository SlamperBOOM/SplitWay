//go:build linux && !android

package linux

import (
	"context"
	"encoding/json"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"

	"splitway/internal/engine"
	"splitway/internal/engine/singbox"
)

func directDevice(ctx context.Context) string {
	var rows []struct{ Dev string }
	b, e := inspect(ctx, "/usr/sbin/ip", "-j", "route", "show", "table", "main", "default")
	if e == nil && json.Unmarshal([]byte(b), &rows) == nil {
		for _, row := range rows {
			if row.Dev != "" && row.Dev != singbox.TunName && row.Dev != exitName {
				return row.Dev
			}
		}
	}
	return ""
}

func pingMedian(ctx context.Context, ip netip.Addr, iface string) int64 {
	if !ip.IsGlobalUnicast() {
		return 0
	}
	args := []string{"-n", "-c", "3", "-i", "0.25", "-W", "1", "-w", "4"}
	if iface != "" {
		args = append(args, "-I", iface)
	}
	body, e := inspect(ctx, "/usr/bin/ping", append(args, ip.String())...)
	if e != nil {
		return 0
	}
	var samples []int64
	for line := range strings.Lines(body) {
		_, value, ok := strings.Cut(strings.Replace(line, "time<", "time=", 1), "time=")
		if !ok {
			continue
		}
		ms, _, _ := strings.Cut(value, " ")
		if d, e := strconv.ParseFloat(ms, 64); e == nil {
			samples = append(samples, max(1, int64(d+.5)))
		}
	}
	if len(samples) == 0 {
		return 0
	}
	slices.Sort(samples)
	return samples[len(samples)/2]
}

// Measure can only run the same validated profiles and the fixed delay
// endpoint as the Windows client. It cannot change routes or firewall rules.
func Measure(ctx context.Context, links ProbeLinks, hash string) []int64 {
	if len(links) == 0 || len(links) > MaxProbes {
		return nil
	}
	result := make([]int64, len(links))
	if len(hash) != 64 || engine.HashFile(corePath) != hash {
		return result
	}
	dev := directDevice(ctx)
	if dev == "" {
		return result
	}
	var mu sync.Mutex
	var preparers, pings sync.WaitGroup
	targets := map[string]singbox.Target{}
	for i, link := range links {
		preparers.Go(func() {
			p, sec, e := ParseProfile(link, "")
			if e != nil {
				return
			}
			if p.Protocol.IsProxy() {
				x, e := singbox.NewProxy(nil).Prepare(ctx, p, sec)
				if e != nil || len(x.ServerIPs) == 0 {
					return
				}
				for _, a := range x.ServerIPs {
					if !a.IsGlobalUnicast() || singbox.TunPrefix.Contains(a) || singbox.TunPrefix6.Contains(a) {
						return
					}
				}
				mu.Lock()
				targets[strconv.Itoa(i)] = singbox.Target{Outbound: x.Outbound}
				mu.Unlock()
				return
			}
			ips, e := net.DefaultResolver.LookupNetIP(ctx, "ip", p.Host())
			if e == nil {
				pings.Go(func() { result[i] = pingMedian(ctx, firstIP(ips, ""), dev) })
			}
		})
	}
	preparers.Wait()
	times, _ := singbox.ProbeDelays(ctx, corePath, dev, targets)
	pings.Wait()
	for token, d := range times {
		if i, e := strconv.Atoi(token); e == nil && i >= 0 && i < len(result) {
			result[i] = max(1, d.Milliseconds())
		}
	}
	return result
}
