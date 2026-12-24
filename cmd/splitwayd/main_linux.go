//go:build linux && !android

package main

import (
	"context"
	"log"
	"net"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"syscall"

	"splitway/internal/engine"
	"splitway/internal/platform/linux"
	"splitway/internal/policy"
	"splitway/internal/profile"
)

// Set by the package build after verification of the pinned upstream source.
var engineHash string

func main() {
	if os.Geteuid() != 0 {
		log.Fatal("splitwayd requires systemd")
	}
	lock, err := linux.AcquireRuntime()
	if err != nil {
		log.Fatal("cannot claim SplitWay runtime")
	}
	defer lock.Close()
	if len(os.Args) == 2 && os.Args[1] == "--recover" {
		if linux.RecoverRuntime(context.Background()) != nil {
			log.Fatal("cannot verify previous VPN routing state")
		}
		return
	}
	if os.Getenv("LISTEN_PID") != strconv.Itoa(os.Getpid()) || os.Getenv("LISTEN_FDS") != "1" || len(engineHash) != 64 {
		log.Fatal("splitwayd requires systemd socket activation and a pinned engine")
	}
	fd := os.NewFile(3, "splitway.socket")
	l, err := net.FileListener(fd)
	_ = fd.Close()
	if err != nil || l.Addr().Network() != "unix" || l.Addr().String() != linux.Socket {
		log.Fatal("unexpected service socket")
	}
	defer l.Close()
	if linux.RecoverRuntime(context.Background()) != nil {
		// Keep owner-authorized unlock and diagnostics available even if a
		// foreign policy rule prevents recovery. canStart still checks it.
		log.Print("cannot verify previous VPN routing state")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer cancel()
	go func() { <-ctx.Done(); _ = l.Close() }()
	s := server{measure: func(ctx context.Context, links linux.ProbeLinks) []int64 {
		return linux.Measure(ctx, links, engineHash)
	}, guard: linux.SystemFirewall(), run: func(ctx context.Context, p profile.Profile, secret engine.Secrets, plan policy.Plan, arm linux.Arm, ctl linux.Control) error {
		return linux.Run(ctx, p, secret, plan, engineHash, arm, ctl)
	}}
	var clients sync.WaitGroup
	slots := make(chan struct{}, 8)
	for {
		c, err := l.Accept()
		if err != nil {
			cancel()
			break
		}
		uid, err := linux.PeerUID(c.(*net.UnixConn), false)
		if err != nil {
			_ = c.Close()
			continue
		}
		select {
		case slots <- struct{}{}:
			clients.Go(func() { defer func() { <-slots }(); s.serve(ctx, c, uid) })
		default:
			_ = c.Close()
		}
	}
	clients.Wait()
}
