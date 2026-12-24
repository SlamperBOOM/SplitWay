//go:build linux && !android

package singbox

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"os/exec"
	"syscall"
	"time"
)

// ProbeDelays runs a disposable meter. No disk file or command line
// contains the profile's secrets. The caller verifies the package hash.
func ProbeDelays(ctx context.Context, bin, iface string, targets map[string]Target) (map[string]time.Duration, error) {
	if len(targets) == 0 {
		return nil, nil
	}
	port, err := freePort()
	if err != nil {
		return nil, err
	}
	var raw [32]byte
	rand.Read(raw[:])
	secret := hex.EncodeToString(raw[:])
	cfg, err := testConfig(targets, &iface, port, secret)
	if err != nil {
		return nil, err
	}
	defer clear(cfg)
	life, stop := context.WithCancel(ctx)
	defer stop()
	cmd := exec.CommandContext(life, bin, "run", "-c", "stdin")
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	cmd.Stdin = bytes.NewReader(cfg)
	cmd.Env = []string{"PATH=/usr/bin:/usr/sbin", "LC_ALL=C"}
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	defer func() { stop(); <-done }()
	return requestDelays(ctx, targets, port, secret, TestURL, 4*time.Second, done)
}
