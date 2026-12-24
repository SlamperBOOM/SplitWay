//go:build (linux && !android) || darwin

package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"time"

	"splitway/internal/platform/linux"
	"splitway/internal/session"
)

func (v *VPN) Latency() (map[string]session.Latency, error) {
	return v.measureLatency(true)
}

// Both the proxy meter and the native ICMP probe have shorter windows than
// the IPC request. A stalled desktop may still receive a well-formed reply
// after missing an entire probe. Observe scheduling independently of I/O.
func (v *VPN) latencyBatch(ctx context.Context, links linux.ProbeLinks) (linux.Reply, bool, error) {
	const probeWindow = 4 * time.Second
	type result struct {
		reply linux.Reply
		err   error
	}
	done := make(chan result, 1)
	last := time.Now()
	go func() {
		c, err := v.dial(ctx)
		if err != nil {
			done <- result{err: err}
			return
		}
		deadline, _ := ctx.Deadline()
		_ = c.SetDeadline(deadline)
		var reply linux.Reply
		err = json.NewEncoder(c).Encode(linux.Request{Action: "latency", Probes: links})
		if err == nil {
			err = json.NewDecoder(c).Decode(&reply)
		}
		_ = c.Close()
		done <- result{reply: reply, err: err}
	}()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	paused := false
	for {
		select {
		case res := <-done:
			return res.reply, paused || time.Since(last) >= probeWindow, res.err
		case <-tick.C:
			now := time.Now()
			paused = paused || now.Sub(last) >= probeWindow
			last = now
		}
	}
}

func (v *VPN) measureLatency(allowResample bool) (map[string]session.Latency, error) {
	v.mu.Lock()
	st, delay := v.status, v.delayMS
	v.mu.Unlock()
	out := map[string]session.Latency{}
	var links linux.ProbeLinks
	var ids []string
	e := func() error {
		v.dataMu.Lock()
		defer v.dataMu.Unlock()
		if err := v.lib.open(); err != nil {
			return err
		}
		ps, err := v.lib.profiles.List()
		if err != nil {
			return libraryError(err)
		}
		for _, p := range ps {
			via := session.ViaICMP
			if p.Protocol.IsProxy() {
				via = session.ViaProxy
			}
			if st.State == "Connected" && p.ID == st.ProfileID {
				if !p.Protocol.IsProxy() {
					via = session.ViaTunnel
				}
				out[p.ID] = session.Latency{Via: via, NoAnswer: delay <= 0, RTTMs: delay}
				continue
			}
			out[p.ID] = session.Latency{Via: via, NoAnswer: true}
			text, e := v.lib.profileText(p)
			if e != nil {
				continue
			}
			links = append(links, text)
			ids = append(ids, p.ID)
		}
		return nil
	}()
	if e != nil {
		return nil, e
	}
	ctx, cancel := context.WithTimeout(v.context(), 15*time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	for first := 0; first < len(links); {
		end := first
		size := 0
		for end < len(links) && end-first < linux.MaxProbes {
			size += len(links[end])
			if size > 3<<20 {
				break
			}
			end++
		}
		if end == first {
			first++
			continue
		}
		reply, paused, err := v.latencyBatch(ctx, links[first:end])
		valid := err == nil && reply.State == "Measured" && len(reply.Measurements) == end-first
		timeout := err != nil && (errors.Is(err, context.DeadlineExceeded) || os.IsTimeout(err))
		// Resample from current profiles once. Reject stale data even on the
		// second attempt. Never retry a denial, bad frame or ordinary timeout.
		if paused || time.Since(deadline) >= linux.Handshake {
			if allowResample && v.context().Err() == nil && (valid || timeout) {
				cancel()
				return v.measureLatency(false)
			}
			return out, nil
		}
		if !valid {
			return out, nil
		}
		for i, d := range reply.Measurements {
			id := ids[first+i]
			out[id] = session.Latency{Via: out[id].Via, NoAnswer: d <= 0, RTTMs: d}
		}
		first = end
	}
	return out, nil
}
