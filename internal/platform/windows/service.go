package windows

import (
	"context"
	"errors"
	"fmt"
	"time"

	win "golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

// ServiceName is the Windows service name.
const ServiceName = "splitway-svc"

// ErrServiceExists is returned by InstallService when the service is already registered.
var ErrServiceExists = errors.New("service already exists")

// InstallService registers exePath as an auto-start LocalSystem service that restarts on failure.
func InstallService(exePath string) error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect() //nolint:errcheck
	if s, err := m.OpenService(ServiceName); err == nil {
		_ = s.Close()
		return fmt.Errorf("%s: %w", ServiceName, ErrServiceExists)
	}
	s, err := m.CreateService(ServiceName, exePath, mgr.Config{
		DisplayName:  ServiceName,
		Description:  "Privileged part of Splitway: VPN engines, split-tunnel routing, kill switch.",
		StartType:    mgr.StartAutomatic,
		ErrorControl: mgr.ErrorNormal,
	}, "run")
	if err != nil {
		return err
	}
	defer s.Close()
	return s.SetRecoveryActions([]mgr.RecoveryAction{
		{Type: mgr.ServiceRestart, Delay: 5 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 30 * time.Second},
	}, 24*3600)
}

// UninstallService stops (if running) and deletes the service.
func UninstallService() error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect() //nolint:errcheck
	s, err := m.OpenService(ServiceName)
	if errors.Is(err, win.ERROR_SERVICE_DOES_NOT_EXIST) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("open service %s: %w", ServiceName, err)
	}
	defer s.Close()
	if st, err := s.Control(svc.Stop); err == nil {
		for deadline := time.Now().Add(15 * time.Second); st.State != svc.Stopped && time.Now().Before(deadline); {
			time.Sleep(300 * time.Millisecond)
			if st, err = s.Query(); err != nil {
				break
			}
		}
	}
	return s.Delete()
}

// IsService reports whether the process was started by the service control manager.
func IsService() bool {
	ok, err := svc.IsWindowsService()
	return err == nil && ok
}

// IsAdmin reports whether the process token is elevated.
func IsAdmin() bool {
	return win.GetCurrentProcessToken().IsElevated()
}

// RunService runs fn under the service control manager until Stop or Shutdown cancels ctx.
func RunService(fn func(ctx context.Context) error) error {
	return svc.Run(ServiceName, &handler{fn: fn})
}

// pbtAPMResumeAutomatic is the power event sent on every wake from sleep.
const pbtAPMResumeAutomatic = 0x12

type handler struct {
	fn func(ctx context.Context) error
}

func (h *handler) Execute(_ []string, req <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- h.fn(ctx) }()
	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown | svc.AcceptPowerEvent}
	for {
		select {
		case err := <-done:
			status <- svc.Status{State: svc.Stopped}
			if err != nil && !errors.Is(err, context.Canceled) {
				return true, 1
			}
			return false, 0
		case c := <-req:
			switch c.Cmd {
			case svc.Interrogate:
				status <- c.CurrentStatus
			case svc.PowerEvent:
				if c.EventType == pbtAPMResumeAutomatic {
					signalResume()
				}
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending}
				cancel()
			}
		}
	}
}

// NoopDNS is the DNSManager: the client never changes system DNS (sing-box strict_route blocks
// DNS sent around the TUN, research R1), so there is nothing to snapshot or restore.
type NoopDNS struct{}

func (NoopDNS) Snapshot() (DNSSnapshot, error) { return DNSSnapshot{}, nil }
func (NoopDNS) Restore(DNSSnapshot) error      { return nil }

var flushDNS = win.NewLazySystemDLL("dnsapi.dll").NewProc("DnsFlushResolverCache")

// FlushDNS empties the Windows DNS cache, as ipconfig /flushdns does. While sing-box runs, the
// cache fills with answers from the VPN's resolver; after the session they can name addresses
// that are unreachable directly (003 final lab run 2026-12-08: a direct fetch hung for 15 s).
func FlushDNS() error {
	if r, _, err := flushDNS.Call(); r == 0 {
		return fmt.Errorf("DnsFlushResolverCache: %w", err)
	}
	return nil
}

// DeleteServiceIfExists stops (waiting up to 5 s) and deletes a service if it is registered.
// Used once for the 0.1.x AmneziaWG tunnel service (002 research R5).
func DeleteServiceIfExists(name string) (bool, error) {
	m, err := mgr.Connect()
	if err != nil {
		return false, err
	}
	defer m.Disconnect() //nolint:errcheck
	s, err := m.OpenService(name)
	if err != nil {
		return false, nil
	}
	defer s.Close()
	if st, err := s.Control(svc.Stop); err == nil {
		for deadline := time.Now().Add(5 * time.Second); st.State != svc.Stopped && time.Now().Before(deadline); {
			time.Sleep(200 * time.Millisecond)
			if st, err = s.Query(); err != nil {
				break
			}
		}
	}
	return true, s.Delete()
}

// serviceDACL is the default service DACL with start and stop (RP, WP) added for interactive
// users (IU): with "keep running" off the GUI stops the service on Quit and starts it again
// without an elevation prompt. They can already disconnect over the pipe, which has the same
// ACL, so stopping the service grants nothing new.
const serviceDACL = "D:(A;;CCLCSWRPWPDTLOCRRC;;;SY)(A;;CCDCLCSWRPWPDTLOCRSDRCWDWO;;;BA)(A;;CCLCSWRPWPLOCRRC;;;IU)(A;;CCLCSWLOCRRC;;;SU)"

// GrantGUIControl sets serviceDACL on the service (vpnsvc install, also on upgrades).
func GrantGUIControl() error {
	sd, err := win.SecurityDescriptorFromString(serviceDACL)
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return withService(func(s *mgr.Service) error {
		return win.SetSecurityInfo(s.Handle, win.SE_SERVICE, win.DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
	})
}

// SetAutoStart makes the service start with Windows (true) or only on demand (false).
func SetAutoStart(auto bool) error {
	t := uint32(win.SERVICE_DEMAND_START)
	if auto {
		t = win.SERVICE_AUTO_START
	}
	return withService(func(s *mgr.Service) error {
		return win.ChangeServiceConfig(s.Handle, win.SERVICE_NO_CHANGE, t, win.SERVICE_NO_CHANGE, nil, nil, nil, nil, nil, nil, nil)
	})
}

func withService(f func(*mgr.Service) error) error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect() //nolint:errcheck
	s, err := m.OpenService(ServiceName)
	if err != nil {
		return err
	}
	defer s.Close()
	return f(s)
}

// StartFromGUI starts the service with the rights GrantGUIControl gives a signed-in user; a
// running service is not an error.
func StartFromGUI() error {
	return userService(win.SERVICE_START, func(h win.Handle) error {
		if err := win.StartService(h, 0, nil); err != nil && !errors.Is(err, win.ERROR_SERVICE_ALREADY_RUNNING) {
			return err
		}
		return nil
	})
}

// StopFromGUI asks the service to stop and returns at once; the service disconnects first.
// A stopped service is not an error.
func StopFromGUI() error {
	return userService(win.SERVICE_STOP, func(h win.Handle) error {
		var st win.SERVICE_STATUS
		if err := win.ControlService(h, win.SERVICE_CONTROL_STOP, &st); err != nil && !errors.Is(err, win.ERROR_SERVICE_NOT_ACTIVE) {
			return err
		}
		return nil
	})
}

// userService opens the service with only the access asked for (mgr.Connect needs administrator).
func userService(access uint32, f func(win.Handle) error) error {
	m, err := win.OpenSCManager(nil, nil, win.SC_MANAGER_CONNECT)
	if err != nil {
		return err
	}
	defer win.CloseServiceHandle(m) //nolint:errcheck
	name, _ := win.UTF16PtrFromString(ServiceName)
	h, err := win.OpenService(m, name, access)
	if err != nil {
		return err
	}
	defer win.CloseServiceHandle(h) //nolint:errcheck
	return f(h)
}

// ServicePID returns the running service's PID without requesting administrative SCM access.
func ServicePID() (uint32, error) {
	var pid uint32
	err := userService(win.SERVICE_QUERY_STATUS, func(h win.Handle) error {
		status, err := (&mgr.Service{Handle: h}).Query()
		if err != nil {
			return err
		}
		if status.State != svc.Running || status.ProcessId == 0 {
			return win.ERROR_SERVICE_NOT_ACTIVE
		}
		pid = status.ProcessId
		return nil
	})
	return pid, err
}
