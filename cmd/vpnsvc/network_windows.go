package main

import (
	"errors"

	"splitway/internal/engine/singbox"
	"splitway/internal/platform/windows"
	"splitway/internal/platform/windows/wfp"
	"splitway/internal/policy"
	"splitway/internal/session"
)

func (e engines) protection(filters windows.FilterManager, sidecar ...string) func(policy.Protection) error {
	return wfp.Protector(filters, singbox.TunName, append([]string{e.singBox}, sidecar...)...)
}

type exitRoutes struct{ windows.RouteManager }

func (r exitRoutes) AddExitRoute(name string, ipv6 bool) error {
	err := r.RouteManager.AddExitRoute(name, ipv6)
	if errors.Is(err, windows.ErrRouteRollback) {
		return errors.Join(session.ErrRouteRollback, err)
	}
	return err
}

func forwardNetwork(w windows.NetWatcher, mgr *session.Manager) {
	for event := range w.Events() {
		var kind session.NetEventKind
		switch event.Kind {
		case windows.NetworkChanged:
			kind = session.NetworkChanged
		case windows.Resume:
			kind = session.Resume
		default:
			continue
		}
		mgr.NotifyNetwork(session.NetEvent{Kind: kind, Interface: event.Interface})
	}
}
