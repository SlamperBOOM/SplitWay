//go:build (linux && !android) || darwin

package main

import (
	"bytes"
	"errors"
	"image/png"
	"strings"
	"time"
	"unicode"

	"splitway/internal/ipc"
	"splitway/internal/profile"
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

func (v *VPN) PrepareShare(subscriptionID, profileID, action, scope string) ShareReview {
	v.shareMu.Lock()
	defer v.shareMu.Unlock()
	v.pendingShare = pendingShare{}
	target := ipc.ShareTarget{SubscriptionID: subscriptionID, ProfileID: profileID}
	if !validShareScope(scope, target) || action != "copy" && action != "qr" {
		return ShareReview{Status: "failed"}
	}
	info, _, err := v.shareValue(target, "")
	if err != nil {
		return ShareReview{Status: shareError(err)}
	}
	approval := ipc.ShareExportParams{ShareTarget: target, Revision: info.Revision}
	if approval.Validate() != nil || shareName(info.Name) == "" {
		return ShareReview{Status: "failed"}
	}
	id := store.NewID()
	v.pendingShare = pendingShare{approval: shareApproval{ShareExportParams: approval, Action: action, Scope: scope}, id: id, expires: time.Now().Add(2 * time.Minute)}
	return ShareReview{ID: id, Status: "ready", Scope: scope, Name: shareName(info.Name)}
}
func (v *VPN) shareValue(t ipc.ShareTarget, revision string) (subscription.ShareInfo, string, error) {
	v.dataMu.Lock()
	defer v.dataMu.Unlock()
	if err := v.lib.open(); err != nil {
		return subscription.ShareInfo{}, "", err
	}
	return v.lib.subscriptions.Share(t.SubscriptionID, t.ProfileID, revision)
}
func shareError(err error) string {
	switch {
	case errors.Is(err, profile.ErrUnshareable):
		return "unsupported"
	case errors.Is(err, subscription.ErrNotFound):
		return "changed"
	case errors.Is(err, errSecret):
		return "denied"
	}
	return "failed"
}

func (v *VPN) CancelShare(id string) {
	v.shareMu.Lock()
	defer v.shareMu.Unlock()
	if v.pendingShare.id == id {
		v.pendingShare = pendingShare{}
	}
}

// Secrets are delivered only to the OS clipboard or the native QR window.
// The WebView receives an opaque single-use ticket and a result code.
func (v *VPN) ConfirmShare(id string) string {
	v.shareMu.Lock()
	p := v.pendingShare
	if id == "" || p.id != id {
		v.shareMu.Unlock()
		return "changed"
	}
	v.pendingShare = pendingShare{}
	v.shareMu.Unlock()
	if !time.Now().Before(p.expires) {
		return "changed"
	}
	info, uri, err := v.shareValue(p.approval.ShareTarget, p.approval.Revision)
	if err != nil {
		return shareError(err)
	}
	if uri == "" {
		return "failed"
	}
	if p.approval.Action == "copy" {
		v.dismiss(uri)
		if v.desktop.writeClipboard == nil || !v.desktop.writeClipboard(uri) {
			return "writeFailed"
		}
		return "copied"
	}
	img, err := shareImage(uri, 520)
	if errors.Is(err, errQRSize) {
		return "tooLong"
	}
	if err != nil || v.desktop.showQR == nil {
		return "failed"
	}
	settings, _ := v.GetSettings()
	var buf bytes.Buffer
	defer func() { clear(buf.Bytes()); clear(img.Pix) }()
	if png.Encode(&buf, img) != nil || v.desktop.showQR(buf.Bytes(), shareName(info.Name), language(settings)) != nil {
		return "failed"
	}
	return "shown"
}
