package session

import (
	"context"
	"time"
)

// TrafficMeta is absent for ordinary adapter counters and outside a proxy connection.
type TrafficMeta struct {
	TrafficEpoch string    `json:"trafficEpoch,omitempty"`
	TrafficState string    `json:"trafficState,omitempty"`
	SampledAt    time.Time `json:"sampledAt,omitzero"`
}

const (
	trafficWaiting     = "waiting"
	trafficAvailable   = "available"
	trafficUnavailable = "unavailable"
	sampleExpiry       = 3 * time.Second
)

// The first read of a retained process anchors this connection. After a
// rollback or a missed baseline there is no way to reconstruct its total.
type proxyCounters struct {
	baseUp, baseDown  uint64
	lastUp, lastDown  uint64
	needBase, invalid bool
	lastGood          time.Time
	event             TrafficEvent
}

func (c *proxyCounters) sample(up, down uint64, err error, now time.Time) TrafficEvent {
	switch {
	case c.invalid || (c.needBase && err != nil) || (err == nil && (up < c.lastUp || down < c.lastDown)):
		c.invalid = true
	case err != nil:
		if now.Sub(c.lastGood) < sampleExpiry {
			return c.event
		}
	default:
		if c.needBase {
			c.baseUp, c.baseDown = up, down
			c.needBase = false
		}
		c.lastUp, c.lastDown = up, down
		c.lastGood = now
		c.event.BytesUp, c.event.BytesDown = up-c.baseUp, down-c.baseDown
		c.event.TrafficState = trafficAvailable
		c.event.SampledAt = now.UTC()
		return c.event
	}
	c.event = TrafficEvent{TrafficMeta: TrafficMeta{TrafficEpoch: c.event.TrafficEpoch, TrafficState: trafficUnavailable}}
	return c.event
}

// One serial reader per connected proxy. Only serve receives results, so
// cancellation, a process exit or a new connection retires the whole stream.
func pollProxy(ctx context.Context, source ProxyTrafficSource, exited <-chan struct{}, reused bool, initial Status) <-chan TrafficEvent {
	results := make(chan TrafficEvent)
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		c := proxyCounters{needBase: reused, invalid: source == nil, lastGood: initial.StartedAt, event: TrafficEvent{TrafficMeta: initial.TrafficMeta}}
		for {
			var up, down uint64
			var err error
			if !c.invalid {
				readCtx, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
				up, down, err = source.ProxyTraffic(readCtx, exited)
				if readCtx.Err() != nil {
					err = readCtx.Err()
				}
				cancel()
			}
			ev := c.sample(up, down, err, time.Now())
			select {
			case <-ctx.Done():
				return
			case <-exited:
				return
			case results <- ev:
			}
			select {
			case <-ctx.Done():
				return
			case <-exited:
				return
			case <-ticker.C:
			}
		}
	}()
	return results
}
