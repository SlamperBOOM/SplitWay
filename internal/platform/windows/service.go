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
const ServiceName = "CustomVPNClient"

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
		DisplayName:  "CustomVPNClient Service",
		Description:  "Privileged part of CustomVPNClient: VPN engines, split-tunnel routing, kill switch.",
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
	if err != nil {
		return fmt.Errorf("service %s is not installed", ServiceName)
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
