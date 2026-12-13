package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"time"

	"splitway/internal/backup"
	"splitway/internal/engine/awg"
	"splitway/internal/engine/openvpn"
	"splitway/internal/engine/singbox"
	"splitway/internal/ipc"
	"splitway/internal/logging"
	"splitway/internal/platform/windows"
	"splitway/internal/platform/windows/wfp"
	"splitway/internal/policy"
	"splitway/internal/profile"
	"splitway/internal/rules"
	"splitway/internal/session"
	"splitway/internal/store"
	"splitway/internal/subscription"
	"splitway/rules/presets"
)

// version is stamped by installer/build.ps1 (-X main.version).
var version = "1.0.0-dev"

const usage = `usage: splitway-svc <command>
  install     register the service and install the OpenVPN driver and adapter (administrator)
  uninstall   remove the service, adapter and (if unshared) driver (administrator)
  purge       delete the data folder: profiles, keys, rules, settings, logs (administrator)
  run         run the service (used by the service manager; in a console for debugging)
  --repair    remove stale filters and adapters and restore network state (administrator)`

func main() {
	cmd := "run"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	if err := dispatch(cmd); err != nil {
		fmt.Fprintln(os.Stderr, "splitway-svc:", err)
		os.Exit(1)
	}
}

func dispatch(cmd string) error {
	switch cmd {
	case "install":
		return install()
	case "uninstall":
		return uninstall()
	case "purge":
		return purge()
	case "--repair", "repair":
		if !windows.IsAdmin() {
			return fmt.Errorf("--repair needs administrator rights")
		}
		dataDir := store.DefaultDir()
		log := logging.New(os.Stderr, "info")
		filters, err := wfp.Open(true)
		if err != nil {
			return err
		}
		defer filters.Close()
		return recovery(store.New(dataDir), log, filters, filepath.Join(dataDir, "run")).Run()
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

func recovery(st *store.Store, log *slog.Logger, filters windows.FilterManager, workDir string) session.Recovery {
	return session.Recovery{
		WorkDir:  workDir,
		Filters:  filters,
		Adapters: newStaleExits(windows.NewExitRoutes(), findEngines()),
		DNS:      windows.NoopDNS{}, // system DNS is never changed (strict_route, research R1)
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
	// A service has no stderr: without this a panic in any goroutine leaves no trace (lab us5).
	if f, err := os.OpenFile(filepath.Join(dataDir, "logs", "crash.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil { //nolint:gosec // fixed path under the service data dir
		_ = debug.SetCrashOutput(f, debug.CrashOptions{})
		_ = f.Close() // SetCrashOutput keeps its own duplicate
	}
	log := logging.New(logFile, "info")
	slog.SetDefault(log)
	log.Info("service starting", "version", version)

	st := store.New(dataDir)
	workDir := filepath.Join(dataDir, "run") // inherits the SYSTEM/Administrators-only ACL
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		return err
	}
	// Non-dynamic: kill switch filters outlive a crash (no leak); recovery below removes them on
	// the restart the service manager performs (FR-018).
	filters, err := wfp.Open(false)
	if err != nil {
		return fmt.Errorf("WFP: %w", err)
	}
	defer filters.Close()
	if err := recovery(st, log, filters, workDir).Run(); err != nil {
		log.Error("startup recovery incomplete", "err", err)
	}

	router := ipc.NewRouter()
	router.Log = log
	ipc.Register(router, "hello", func(context.Context, ipc.HelloParams) (ipc.HelloResult, error) {
		return ipc.HelloResult{ServiceVersion: version, Protocol: ipc.ProtocolVersion}, nil
	})
	policies := &policy.Repo{Store: st, Log: log}
	secrets := &store.Secrets{Dir: filepath.Join(dataDir, "secrets"), P: windows.DPAPI{}, Secure: windows.SecureDir}
	if err := st.RecoverRestore(secrets); err != nil {
		log.Warn("restore cleanup pending", "err", err)
	}
	profiles := &profile.Repo{Store: st, Secrets: secrets}
	policies.InUse = func(id string) ([]string, error) {
		ps, err := profiles.List()
		var names []string
		for _, p := range ps {
			if p.PolicyID == id {
				names = append(names, p.Name)
			}
		}
		return names, err
	}
	profiles.PolicyExists = func(id string) bool { _, err := policies.Get(id); return err == nil }
	// The first load converts version-1 policies (004 plan D6); profiles on a dropped policy
	// then get none. A read error keeps the profiles as they are: connect fails closed on it.
	if ids, err := policies.ListPolicies(); err != nil {
		log.Error("policies unreadable", "err", err)
	} else {
		known := map[string]bool{}
		for _, p := range ids {
			known[p.ID] = true
		}
		if n, err := profiles.ClearUnknownPolicies(func(id string) bool { return known[id] }); err != nil {
			log.Error("clearing missing policies from profiles failed", "err", err)
		} else if n > 0 {
			log.Info("profiles on a missing policy now have none", "count", n)
		}
	}

	eng := findEngines()
	if eng.lockErr != nil {
		log.Error("engines.lock unavailable; connecting will fail", "err", eng.lockErr)
	}
	server := ipc.NewServer(router)
	probe := session.Probe{TunPrefix: singbox.TunPrefix, DNSPort: 53}
	ours := []string{singbox.TunName, awg.TunnelName, openvpn.DCOAdapter}
	var netw windows.NetWatcher
	if w, err := windows.WatchNetwork(ours...); err != nil {
		log.Error("network watcher unavailable; network changes will not reconnect", "err", err)
	} else {
		defer w.Close() //nolint:errcheck
		netw = w
	}
	resolver := &policy.Resolver{Lookup: systemLookup}
	servers := newServerLookup()
	var subs *subscription.Service // set below; the manager's events reach it once it exists
	mgr := session.NewManager(session.Deps{
		Profiles:     profiles.Get,
		Secrets:      secrets.Get,
		Policies:     policies.ForProfile,
		Lists:        policies.GetList,
		Resolver:     resolver,
		TunnelLookup: probe.TunnelLookup,
		CheckProxy:   probe.CheckProxy,
		LocalDNS:     func() []netip.Addr { return windows.DefaultDNS(ours...) },
		RuleDir:      workDir,
		Engine:       eng.forProfile(workDir, servers),
		DataPlane:    singbox.NewSupervisor(eng.singBox, workDir, eng.lock),
		DataPlaneBin: eng.singBox,
		FlushDNS:     windows.FlushDNS,
		Filters:      filters,
		Routes:       windows.NewExitRoutes(),
		Verify:       probe.Check,
		VerifyRoutes: probe.CheckRoutes,
		VerifyExit:   probe.Exit,
		Publish: func(event string, data any) {
			server.Publish(event, data)
			// Profiles that left a subscription while connected go once disconnected (003 US11).
			if e, ok := data.(session.StateEvent); ok && e.State == session.Disconnected && subs != nil {
				go func() {
					if err := subs.Reap(); err != nil {
						log.Error("subscription profiles not removed", "err", err)
					}
				}()
			}
		},
		Net: netw,
		Log: log,

		AllProfiles:   profiles.List,
		ResolveServer: servers.lookup,
		Ping:          windows.Ping,
		URLTest:       singbox.NewTester(eng.singBox, workDir, eng.lock, func() string { return windows.DefaultInterface(ours...) }).Delays,
	})
	defer mgr.Disconnect() //nolint:errcheck
	settings := &store.SettingsRepo{Store: st}
	ipc.RegisterSession(router, rememberLast{Manager: mgr, settings: settings, log: log})
	ipc.RegisterSettings(router, settings, guiAutostart().Set, windows.SetAutoStart)
	// The start type follows keepRunning (off: on demand, the GUI starts it); also corrects an
	// upgrade from a version that always started with Windows.
	if s, err := settings.Get(); err != nil {
		log.Error("settings unreadable; start type unchanged", "err", err)
	} else if err := windows.SetAutoStart(s.KeepRunning); err != nil {
		log.Error("set start type", "keepRunning", s.KeepRunning, "err", err)
	}
	logDir := filepath.Join(dataDir, "logs")
	ipc.RegisterLogs(router, func() (string, error) { return logging.Export(logDir, 3<<20) }) // JSON escaping can double it; the IPC limit is 8 MiB
	ipc.RegisterPolicy(router, policies, mgr.PolicyChanged)
	ipc.RegisterPresets(router, &rules.Catalog{Embedded: presets.Files, Dir: filepath.Join(dataDir, "presets")}, policies, mgr.PolicyChanged)
	ipc.RegisterProfile(router, profiles, mgr.PolicyChanged)
	ipc.RegisterLatency(router, mgr.Latency)
	subs = &subscription.Service{Store: st, Secrets: secrets, Profiles: profiles,
		Fetch: func(ctx context.Context, u string) ([]byte, http.Header, error) {
			return subscription.Fetch(ctx, nil, u, version)
		},
		Connected: func() string {
			if s := mgr.Status(); s.State != session.Disconnected {
				return s.ProfileID
			}
			return ""
		}}
	ipc.RegisterSubscription(router, subs, server.Publish)
	go refreshSubscriptions(ctx, subs, server.Publish, log)
	ipc.RegisterBackup(router, backup.Repos{Profiles: profiles, Policies: policies, Secrets: secrets, Settings: settings}, version, mgr.Disconnect)
	explainer := &policy.Explainer{
		PolicyOf: func(id string) (policy.Policy, bool, error) {
			p, err := profiles.Get(id)
			if err != nil {
				return policy.Policy{}, false, err
			}
			return policies.ForProfile(p.PolicyID)
		},
		Lists:    policies.GetList,
		Resolver: resolver,
	}
	ipc.RegisterExplain(router, explainer.Explain)

	go func() {
		// At boot the service starts before the network: wait up to a minute for a default route.
		for i := 0; i < 60 && ctx.Err() == nil && !windows.HasDefaultRoute(ours...); i++ {
			time.Sleep(time.Second)
		}
		if ctx.Err() != nil || mgr.Status().State != session.Disconnected { // the user was faster
			return
		}
		id, err := connectOnStart(settings, mgr.Connect)
		if err != nil {
			log.Warn("connect on start failed", "err", err)
			return
		}
		if id != "" {
			log.Info("connect on start: connecting the last profile")
			startRetry{status: mgr.Status, connect: mgr.Connect, tries: 3, pause: 15 * time.Second, poll: time.Second, log: log}.run(ctx, id)
		}
	}()

	l, err := ipc.Listen(ipc.PipeName)
	if err != nil {
		return fmt.Errorf("listen %s: %w", ipc.PipeName, err)
	}
	log.Info("service ready")
	err = server.Serve(ctx, l)
	log.Info("service stopped")
	return err
}

// guiAutostart is the logon entry for the GUI next to the service executable.
func guiAutostart() windows.Autostart {
	exe, _ := os.Executable()
	return windows.GUIAutostart(filepath.Join(filepath.Dir(exe), "splitway-ui.exe"))
}

// systemLookup resolves through the Windows resolver. While connected that query enters the TUN
// and sing-box answers it per its DNS split, so bypass-class names get the local network's
// answer, as the applications using them do (FR-014).
func systemLookup(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}
