package main

import (
	"context"
	"errors"

	"splitway/internal/session"
)

func (op *Operation) clear() {
	if op.Kind != "" {
		op.Kind = ""
		op.Revision++
	}
}

func (v *VPN) beginOperation(kind string) (op Operation, ok bool) {
	v.change(func(s *Snapshot) {
		if kind == "disconnect" && (s.Operation.Kind == "connect" || s.Status.State == session.Connecting) {
			kind = "cancel"
		}
		cancellingConnect := kind == "cancel" && s.Operation.Kind == "connect"
		if s.Operation.Kind != "" && !cancellingConnect {
			return
		}
		op = Operation{Kind: kind, Revision: s.Operation.Revision + 1}
		s.Operation = op
		ok = true
	})
	return
}

func (v *VPN) finishOperation(op Operation) {
	v.change(func(s *Snapshot) {
		if s.Operation == op {
			s.Operation.clear()
		}
	})
}

func (v *VPN) command(kind, method string, params any) error {
	// A cancel can be requested while Connect is still publishing its first
	// event. Serialize the RPCs so Disconnect cannot overtake Connect.
	if kind == "connect" {
		if !v.commandMu.TryLock() {
			return nil
		}
		defer v.commandMu.Unlock()
	}
	op, ok := v.beginOperation(kind)
	if !ok {
		return nil
	}
	if kind != "connect" {
		v.commandMu.Lock()
		defer v.commandMu.Unlock()
	}
	if v.Operation() != op {
		return nil
	}
	err := v.call(method, params, nil)
	v.completeCommand(op, err, func() { go v.refresh() })
	return err
}

func (v *VPN) completeCommand(op Operation, err error, refresh func()) {
	v.finishOperation(op)
	if errors.Is(err, context.DeadlineExceeded) {
		refresh()
	}
}
