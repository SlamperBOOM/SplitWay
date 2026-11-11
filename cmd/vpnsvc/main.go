package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"

	"customvpnclient/internal/ipc"
	"customvpnclient/internal/logging"
	"customvpnclient/internal/platform/windows"
	"customvpnclient/internal/policy"
	"customvpnclient/internal/profile"
	"customvpnclient/internal/session"
	"customvpnclient/internal/store"
)

const version = "0.1.0-dev"

const usage = `usage: vpnsvc <command>
  install     register the Windows service (administrator)
  uninstall   stop and remove the service (administrator)
  run         run the service (used by the service manager; in a console for debugging)
  --repair    remove stale filters and adapters and restore network state (administrator)`

func main() {
	cmd := "run"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	if err := dispatch(cmd); err != nil {
		fmt.Fprintln(os.Stderr, "vpnsvc:", err)
		os.Exit(1)
	}
}

func dispatch(cmd string) error {
	switch cmd {
	case "install":
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		return windows.InstallService(exe)
	case "uninstall":
		return windows.UninstallService()
	case "--repair", "repair":
		if !windows.IsAdmin() {
			return fmt.Errorf("--repair needs administrator rights")
		}
		dataDir := store.DefaultDir()
		log := logging.New(os.Stderr, "info")
		return recovery(store.New(dataDir), log).Run()
	case "run":
		if windows.IsService() {
			return windows.RunService(run)
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		return run(ctx)
	case "-h", "--help", "help":
		fmt.Println(usage)
		return nil
	default:
		return fmt.Errorf("unknown command %q\n%s", cmd, usage)
	}
}

func recovery(st *store.Store, log *slog.Logger) session.Recovery {
	return session.Recovery{
		Filters:  windows.NoopFilters{},
		Adapters: windows.NoopAdapters{},
		DNS:      windows.NoopDNS{},
		Store:    st,
		Log:      log,
	}
}

// run is the service body: secure the data directory, recover from a previous crash, and
// serve the IPC pipe until ctx is cancelled.
func run(ctx context.Context) error {
	dataDir := store.DefaultDir()
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	if err := windows.SecureDir(dataDir); err != nil {
		return fmt.Errorf("securing %s: %w", dataDir, err)
	}
	logFile, err := logging.OpenRotating(filepath.Join(dataDir, "logs"), "vpnsvc.log", 10<<20, 3)
	if err != nil {
		return err
	}
	defer logFile.Close()
	log := logging.New(logFile, "info")
	slog.SetDefault(log)
	log.Info("service starting", "version", version)

	st := store.New(dataDir)
	if err := recovery(st, log).Run(); err != nil {
		log.Error("startup recovery incomplete", "err", err)
	}

	router := ipc.NewRouter()
	router.Log = log
	ipc.Register(router, "hello", func(context.Context, ipc.HelloParams) (ipc.HelloResult, error) {
		return ipc.HelloResult{ServiceVersion: version, Protocol: ipc.ProtocolVersion}, nil
	})
	policies := &policy.Repo{Store: st}
	ipc.RegisterProfile(router, &profile.Repo{
		Store:         st,
		Secrets:       &store.Secrets{Dir: filepath.Join(dataDir, "secrets"), P: windows.DPAPI{}, Secure: windows.SecureDir},
		DefaultPolicy: policies.EnsureDefault,
	})

	l, err := ipc.Listen(ipc.PipeName)
	if err != nil {
		return fmt.Errorf("listen %s: %w", ipc.PipeName, err)
	}
	log.Info("service ready")
	err = ipc.NewServer(router).Serve(ctx, l)
	log.Info("service stopped")
	return err
}
