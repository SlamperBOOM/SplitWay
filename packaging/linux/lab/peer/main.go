//go:build linux && !android && splitwaylab

// Test-only AmneziaWG peer. Accept the lab's temporary UAPI on stdin.
// This program is never distributed in the client package.
package main

import (
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/amnezia-vpn/amneziawg-go/v3/conn"
	"github.com/amnezia-vpn/amneziawg-go/v3/device"
	"github.com/amnezia-vpn/amneziawg-go/v3/tun"
)

func main() {
	b, err := io.ReadAll(io.LimitReader(os.Stdin, 2048))
	if err != nil || len(b) == 0 || len(b) >= 2048 {
		os.Exit(1)
	}
	t, err := tun.CreateTUN("sw-awg-peer", 1280)
	if err != nil {
		os.Exit(2)
	}
	d := device.NewDevice(t, conn.NewStdNetBind(), &device.Logger{Verbosef: device.DiscardLogf, Errorf: device.DiscardLogf})
	if d.IpcSet(string(b)) != nil || d.Up() != nil {
		d.Close()
		os.Exit(3)
	}
	clear(b)
	c := make(chan os.Signal, 1)
	signal.Notify(c, syscall.SIGTERM, os.Interrupt)
	fmt.Println("READY")
	select {
	case <-d.Wait():
	case <-c:
	}
	d.Close()
}
