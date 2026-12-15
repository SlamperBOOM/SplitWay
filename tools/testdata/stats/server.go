// SPDX-License-Identifier: GPL-3.0-or-later
// SplitWay modification, 2026-12-15. Replaces the upstream gRPC listener
// with read-only snapshots over the supervising process's inherited pipes.
package v2rayapi

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/experimental"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
)

func init() {
	experimental.RegisterV2RayServerConstructor(NewServer)
}

type Server struct {
	statsService *StatsService
	counters     []*atomic.Int64
}

func NewServer(_ log.Logger, options option.V2RayAPIOptions) (adapter.V2RayServer, error) {
	cfg := options.Stats
	if options.Listen != "splitway-stdio" || cfg == nil || !cfg.Enabled ||
		len(cfg.Inbounds) != 0 || len(cfg.Users) != 0 ||
		!(slices.Equal(cfg.Outbounds, []string{"vpn"}) || slices.Equal(cfg.Outbounds, []string{"vpn", "bypass"})) {
		return nil, errors.New("invalid private stats configuration")
	}
	s := &Server{statsService: NewStatsService(*cfg)}
	// Before registering the tracker, bind the same atomic counters used by
	// RoutedConnection, RoutedPacketConnection and RoutedFlow. Initial zero
	// is real. Only the lab configuration also measures the control route.
	for _, tag := range cfg.Outbounds {
		for _, dir := range []string{"uplink", "downlink"} {
			c := s.statsService.loadOrCreateCounter("outbound>>>" + tag + ">>>traffic>>>" + dir)
			s.counters = append(s.counters, c)
		}
	}
	return s, nil
}

func (s *Server) Name() string { return "private traffic counters" }

func (s *Server) StatsService() adapter.ConnectionTracker { return s.statsService }

func (s *Server) Start(stage adapter.StartStage, scope *adapter.Scope) error {
	if stage == adapter.StartStatePostStart {
		go s.serve(scope.Context(), os.Stdin, os.Stdout)
	}
	return nil
}

// The parent owns both pipes for the lifetime of this process. A stalled or
// broken reader cannot block routing. Ignore malformed or unrelated lines.
func (s *Server) serve(ctx context.Context, in io.Reader, out io.Writer) {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 128), 128)
	for sc.Scan() && ctx.Err() == nil {
		id, ok := strings.CutPrefix(sc.Text(), "SWSTATS/1 ")
		if !ok || len(id) != 32 || strings.Trim(id, "0123456789abcdef") != "" {
			continue
		}
		var line strings.Builder
		line.WriteString(sc.Text())
		for _, c := range s.counters {
			fmt.Fprintf(&line, " %d", c.Load())
		}
		line.WriteByte('\n')
		if _, err := io.WriteString(out, line.String()); err != nil {
			return
		}
	}
}
