package main

import (
	"errors"
	"strings"
	"time"
	"unicode"

	"splitway/internal/ipc"
	"splitway/internal/store"
	"splitway/internal/subscription"
)

// Only display metadata and an opaque, single-use dialog ID cross the Wails bridge.
type ShareReview struct {
	Status string `json:"status"`
	ID     string `json:"id"`
	Name   string `json:"name"`
	Scope  string `json:"scope"`
}

type shareApproval struct {
	Backup *ipc.BackupGrant `json:"backup,omitempty"`
	ipc.ShareExportParams
	Action string `json:"action"`
	Scope  string `json:"scope"`
}

type pendingShare struct {
	approval shareApproval
	id       string
	expires  time.Time
}

func shareName(raw string) string {
	// The name comes from the provider. Keep the warning on one line and strip bidi controls.
	name := strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, raw)
	runes := []rune(strings.TrimSpace(name))
	if len(runes) > 100 {
		runes = append(runes[:100], '…')
	}
	return string(runes)
}

// Fail closed if a selected member has lost its ID. Never default to sharing its parent.
func validShareScope(scope string, target ipc.ShareTarget) bool {
	return target.Validate() == nil && ((scope == "profile" && target.ProfileID != "") || (scope == "subscription" && target.ProfileID == ""))
}

func (v *VPN) prepareShare(target ipc.ShareTarget, action, scope string, now time.Time, call func(string, any, any) error) ShareReview {
	if !v.shareMu.TryLock() {
		return ShareReview{Status: "failed"}
	}
	defer v.shareMu.Unlock()
	v.pendingShare = pendingShare{}
	if !validShareScope(scope, target) || (action != "qr" && action != "copy") {
		return ShareReview{Status: "failed"}
	}
	var info subscription.ShareInfo
	if err := call("share.describe", target, &info); err != nil {
		return ShareReview{Status: shareStatus[shareFailure(err)]}
	}
	name := shareName(info.Name)
	approved := ipc.ShareExportParams{ShareTarget: target, Revision: info.Revision}
	if name == "" || approved.Validate() != nil {
		return ShareReview{Status: "failed"}
	}
	id := store.NewID()
	v.pendingShare = pendingShare{approval: shareApproval{ShareExportParams: approved, Action: action, Scope: scope}, id: id, expires: now.Add(2 * time.Minute)}
	return ShareReview{Status: "ready", ID: id, Name: name, Scope: scope}
}

// CancelShare invalidates only this dialog, even if a later one is already open.
func (v *VPN) CancelShare(id string) {
	v.shareMu.Lock()
	defer v.shareMu.Unlock()
	if v.pendingShare.id == id {
		v.pendingShare = pendingShare{}
	}
}

func (v *VPN) confirmShare(id string, now time.Time, launch func(shareApproval) int, sequence func() uint32) string {
	if !v.shareMu.TryLock() {
		return "failed"
	}
	defer v.shareMu.Unlock()
	pending := v.pendingShare
	if id == "" || pending.id != id {
		return "changed"
	}
	// Consume before runas, even on UAC cancellation, timeout or a failed launch.
	v.pendingShare = pendingShare{}
	if !now.Before(pending.expires) {
		return "changed"
	}
	code := launch(pending.approval)
	if (code == shareCopied && pending.approval.Action != "copy") || (code == shareShown && pending.approval.Action != "qr") {
		return "failed"
	}
	if code == shareCopied {
		v.sharedSeq = sequence()
	}
	if status, ok := shareStatus[code]; ok {
		return status
	}
	return "failed"
}

// Only the elevated helper receives the link. Compare the original reviewed revision
// both here and under the service's store lock, even if the name remained unchanged.
func shareWithConsent(approved ipc.ShareExportParams, call func(string, any, any) error, deliver func(string, string) int) int {
	if approved.Validate() != nil {
		return shareDenied
	}
	var info subscription.ShareInfo
	if err := call("share.preview", approved.ShareTarget, &info); err != nil {
		return shareFailure(err)
	}
	name := shareName(info.Name)
	if name == "" || info.Revision != approved.Revision {
		return shareChanged
	}
	var result ipc.ShareResult
	if err := call("share.export", approved, &result); err != nil {
		return shareFailure(err)
	}
	if result.URI == "" {
		return shareFailed
	}
	return deliver(name, result.URI)
}

func shareFailure(err error) int {
	var e *ipc.Error
	if errors.As(err, &e) {
		switch e.Code {
		case ipc.CodeInsufficientRights:
			return shareDenied
		case ipc.CodeProfileInvalid:
			return shareUnsupported
		case ipc.CodeNotFound:
			return shareChanged
		}
	}
	return shareFailed
}

// Use dedicated exit codes. A normal exit, crash or UAC failure must never
// look like a successful copy.
const (
	shareCopied = 80 + iota
	shareCanceled
	shareDenied
	shareChanged
	shareWriteFailed
	shareUnsupported
	shareShown
	shareTooLong
	shareFailed
)

var shareStatus = map[int]string{
	shareShown: "shown", shareTooLong: "tooLong",
	shareCopied: "copied", shareCanceled: "canceled", shareDenied: "denied",
	shareUnsupported: "unsupported", shareChanged: "changed", shareWriteFailed: "writeFailed", shareFailed: "failed",
}
