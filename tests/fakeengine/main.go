// Command fakeengine imitates a VPN engine sidecar for adapter contract tests.
//
// Usage: fakeengine <mode>
//
//	start-ok            print "UP", then "TRAFFIC <up> <down>" every 100 ms; exit when stdin closes
//	fail-auth           print "AUTH_FAILED" and exit 1
//	hang                print nothing, ignore stdin, never exit
//	exit-unexpectedly   print "UP", exit 3 after 300 ms
//	ignore-termination  print "UP", ignore stdin, never exit
package main

import (
	"fmt"
	"io"
	"os"
	"time"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: fakeengine <mode>")
		os.Exit(2)
	}
	switch os.Args[1] {
	case "start-ok":
		fmt.Println("UP")
		stop := make(chan struct{})
		go func() { _, _ = io.Copy(io.Discard, os.Stdin); close(stop) }()
		var up, down uint64
		for {
			select {
			case <-stop:
				return
			case <-time.After(100 * time.Millisecond):
				up, down = up+100, down+250
				fmt.Printf("TRAFFIC %d %d\n", up, down)
			}
		}
	case "fail-auth":
		fmt.Println("AUTH_FAILED")
		os.Exit(1)
	case "hang":
		for {
			time.Sleep(time.Hour)
		} // select{} would trip the deadlock detector
	case "exit-unexpectedly":
		fmt.Println("UP")
		time.Sleep(300 * time.Millisecond)
		os.Exit(3)
	case "ignore-termination":
		fmt.Println("UP")
		for {
			time.Sleep(time.Hour)
		} // select{} would trip the deadlock detector
	default:
		fmt.Fprintln(os.Stderr, "unknown mode", os.Args[1])
		os.Exit(2)
	}
}
