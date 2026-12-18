package main

import (
	"crypto/sha256"
	"errors"
	"strings"
	"unicode/utf8"

	"splitway/internal/profile"
)

// maxClipboardText is the largest clipboard text offered for import (FR-008).
const maxClipboardText = 1 << 20

// looksLikeProfile tells whether clipboard text is worth offering for import: one Amnezia vpn://
// or proxy share link (003 US10), a WireGuard/AmneziaWG config, or an OpenVPN config (a client line
// and a remote line).
func looksLikeProfile(text string) bool {
	if len(text) > maxClipboardText || !utf8.ValidString(text) {
		return false
	}
	s := strings.TrimSpace(text)
	if strings.Contains(s, "[Interface]") {
		return true
	}
	if !strings.ContainsAny(s, " \t\r\n") {
		for _, scheme := range []string{"vpn://", "vless://", "vmess://", "trojan://", "ss://", "hysteria2://", "hy2://"} {
			if strings.HasPrefix(strings.ToLower(s), scheme) {
				return true
			}
		}
	}
	var client, remote bool
	for _, line := range strings.Split(s, "\n") {
		f := strings.Fields(line)
		switch {
		case len(f) == 1 && f[0] == "client":
			client = true
		case len(f) >= 2 && f[0] == "remote":
			remote = true
		}
	}
	return client && remote
}

// offerable: the text looks like a profile and the user has not dismissed it (or imported it).
// Only a hash is kept, in memory (D4).
func (v *VPN) offerable(text string) bool {
	if !looksLikeProfile(text) {
		return false
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	_, seen := v.dismissed[sha256.Sum256([]byte(text))]
	return !seen
}

func (v *VPN) dismiss(text string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.dismissed == nil {
		v.dismissed = map[[32]byte]struct{}{}
	}
	v.dismissed[sha256.Sum256([]byte(text))] = struct{}{}
}

func (v *VPN) clipboardText() string {
	// Regaining focus can trigger a read before the helper exits.
	if !v.shareMu.TryLock() {
		return ""
	}
	defer v.shareMu.Unlock()
	return readImportClipboard(v.sharedSeq)
}

func canImportClipboard(saved, current uint32, marked bool) bool {
	return !marked && (saved == 0 || current != saved)
}

// ClipboardOffer tells whether the clipboard holds a profile to offer. Nothing leaves the GUI.
func (v *VPN) ClipboardOffer() bool { return v.offerable(v.clipboardText()) }

// DismissClipboard stops offering the current clipboard content.
func (v *VPN) DismissClipboard() { v.dismiss(v.clipboardText()) }

// ImportClipboard imports the clipboard text, read again now, so what is imported is what the
// user sees on the clipboard.
func (v *VPN) ImportClipboard() (profile.Profile, error) {
	text := v.clipboardText()
	if !looksLikeProfile(text) {
		return profile.Profile{}, errors.New("NO_PROFILE_TEXT: The clipboard holds no VPN profile")
	}
	v.dismiss(text) // imported or refused: either way, stop offering it
	return v.ImportProfile(strings.TrimSpace(text), "")
}
