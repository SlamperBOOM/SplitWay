//go:build windows

// Command edge013 runs the synthetic page in an isolated Edge profile.
package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/windows"
)

var valid = regexp.MustCompile(`^(pass|fail):[A-Za-z0-9,]{0,256}:[A-Za-z0-9]{1,32}$`)

func main() {
	base, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFilesX86, 0)
	edge := filepath.Join(base, "Microsoft", "Edge", "Application", "msedge.exe")
	if err != nil || len(os.Args) != 2 || filepath.Clean(os.Args[1]) != edge {
		fmt.Println("reason=edge-path")
		os.Exit(1)
	}
	page, err := os.ReadFile("ui.html")
	if err != nil {
		fmt.Println("reason=page")
		os.Exit(1)
	}
	profile, err := os.MkdirTemp("", "s13-")
	if err != nil {
		fmt.Println("reason=profile")
		os.Exit(1)
	}
	code := run(edge, profile, page)
	for i := 0; i < 60; i++ {
		err = os.RemoveAll(profile)
		if err == nil {
			break
		}
		if i == 0 {
			fmt.Println("cleanupRetry=true")
		}
		time.Sleep(250 * time.Millisecond)
	}
	if err != nil {
		fmt.Println("profile=fail", filepath.Base(profile))
		os.Exit(1)
	}
	fmt.Println("profile=pass")
	os.Exit(code)
}

func run(edge, profile string, page []byte) int {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		fmt.Println("reason=listen")
		return 1
	}
	origin := "http://" + ln.Addr().String()
	path := "/" + rand.Text() + "/"
	done := make(chan struct{})
	var once sync.Once
	var loaded atomic.Bool
	var result string
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+path+"{$}", func(w http.ResponseWriter, r *http.Request) {
		loaded.Store(true)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(page)
		// Keep the document loading until React reports, so --dump-dom cannot
		// close the page while an asynchronous assertion is still pending.
		_ = http.NewResponseController(w).Flush()
		select {
		case <-done:
		case <-r.Context().Done():
		case <-time.After(32 * time.Second):
		}
	})
	mux.HandleFunc("POST "+path+"result", func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 320))
		if err != nil || r.Header.Get("Origin") != origin || !valid.Match(b) {
			w.WriteHeader(400)
			return
		}
		once.Do(func() { result = string(b); close(done) })
		w.WriteHeader(204)
	})
	server := http.Server{Handler: mux, ReadTimeout: 5 * time.Second, WriteTimeout: 36 * time.Second}
	go func() { _ = server.Serve(ln) }()
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	// #nosec G204 -- Windows supplies the Edge location. The helper creates the profile and loopback URL itself.
	cmd := exec.CommandContext(ctx, edge, "--headless=new", "--disable-background-networking", "--disable-background-mode", "--no-first-run", "--no-default-browser-check", "--user-data-dir="+profile, "--dump-dom", origin+path)
	cmd.Dir = filepath.Dir(edge)
	err = cmd.Run()
	fmt.Printf("loaded=%t\nedgeExit=%d\n", loaded.Load(), cmd.ProcessState.ExitCode())
	select {
	case <-done:
		fmt.Printf("<output>%s</output>\n", result)
	default:
		fmt.Println("reason=no-result")
	}
	if ctx.Err() != nil {
		fmt.Println("reason=timeout")
		return 1
	}
	if err != nil {
		fmt.Println("reason=edge")
		return 1
	}
	return 0
}
