package openvpn

import (
	"fmt"
	"net/netip"
	"strconv"
	"strings"

	"customvpnclient/internal/profile"
)

// DCOAdapter is the client's own ovpn-dco adapter, created with tapctl.exe and named so it
// never collides with an adapter of a separately installed OpenVPN (002 research R3, FR-005).
const DCOAdapter = "CustomVPNClient-OpenVPN"

// OldDCOAdapter is DCOAdapter's name before 0.3.0; vpnsvc install deletes it on upgrade.
const OldDCOAdapter = "cvpn-ovpn"

// LegacyDCOAdapter is the adapter of the official OpenVPN that 0.1.x used; recovery removes only
// the client's own exit route from it (002 research R5).
const LegacyDCOAdapter = "OpenVPN Data Channel Offload"

// Args is the openvpn.exe command line. It never carries secrets (contract rule 5): keys are
// in the ACL-protected config file, credentials and the management password in files or the
// management channel. Routes and redirect-gateway are refused so only the platform layer
// changes routing (rule 4).
func Args(configPath string, mgmtPort int, mgmtPasswordFile, logPath string) []string {
	return []string{
		"--config", configPath,
		"--route-nopull", "--pull-filter", "ignore", "redirect-gateway",
		"--windows-driver", "ovpn-dco", "--dev-node", DCOAdapter,
		"--management", "127.0.0.1", strconv.Itoa(mgmtPort), mgmtPasswordFile,
		"--management-hold", "--management-query-passwords",
		"--verb", "3", "--log", logPath,
	}
}

// secretBlocks are appended to the stored (secret-free) config at launch.
var secretBlocks = []string{profile.SecretKey, profile.SecretTLSAuth, profile.SecretTLSCrypt, profile.SecretTLSCryptV2}

// BuildConfig returns the launch config: the stored allow-listed config plus the secret key
// blocks. The result is re-validated with the importer, so a tampered store cannot smuggle a
// forbidden directive into openvpn.exe running as SYSTEM. Username and password are never
// written; they go over the management interface.
func BuildConfig(s profile.OpenVPNSettings, secrets map[string]string) (string, error) {
	var b strings.Builder
	b.WriteString(strings.TrimRight(s.Config, "\n"))
	b.WriteByte('\n')
	for _, name := range secretBlocks {
		if v := secrets[name]; v != "" {
			fmt.Fprintf(&b, "<%s>\n%s\n</%s>\n", name, strings.TrimSpace(v), name)
		}
	}
	cfg := b.String()
	check := cfg
	if s.UserPass {
		check += "<auth-user-pass>\nuser\npass\n</auth-user-pass>\n" // placeholder for validation only
	}
	if _, err := profile.Parse(check, "stored.ovpn"); err != nil {
		return "", fmt.Errorf("openvpn: stored profile failed validation: %w", err)
	}
	return cfg, nil
}

// mgmtKind classifies a management-interface line.
type mgmtKind int

const (
	evNone mgmtKind = iota
	evConnected
	evDown
	evBytes
	evNeedAuth
	evAuthFailed
	evHold
	evFatal
	evPasswordPrompt
	evPasswordOK
)

type mgmtEvent struct {
	kind    mgmtKind
	remote  string
	reason  string
	in, out uint64
}

// parseMgmt interprets one line from the management interface.
func parseMgmt(line string) mgmtEvent {
	switch {
	case strings.HasPrefix(line, ">STATE:"):
		f := strings.Split(strings.TrimPrefix(line, ">STATE:"), ",")
		if len(f) < 3 {
			return mgmtEvent{}
		}
		switch f[1] {
		case "CONNECTED":
			if f[2] == "SUCCESS" && len(f) > 4 {
				return mgmtEvent{kind: evConnected, remote: f[4]}
			}
		case "RECONNECTING", "EXITING":
			return mgmtEvent{kind: evDown, reason: f[2]}
		}
	case strings.HasPrefix(line, ">BYTECOUNT:"):
		in, out, ok := strings.Cut(strings.TrimPrefix(line, ">BYTECOUNT:"), ",")
		a, err1 := strconv.ParseUint(in, 10, 64)
		b, err2 := strconv.ParseUint(out, 10, 64)
		if ok && err1 == nil && err2 == nil {
			return mgmtEvent{kind: evBytes, in: a, out: b}
		}
	case strings.HasPrefix(line, ">PASSWORD:Verification Failed"):
		return mgmtEvent{kind: evAuthFailed}
	case strings.HasPrefix(line, ">PASSWORD:Need 'Auth'"):
		return mgmtEvent{kind: evNeedAuth}
	case strings.HasPrefix(line, ">HOLD:"):
		return mgmtEvent{kind: evHold}
	case strings.HasPrefix(line, ">FATAL:"):
		return mgmtEvent{kind: evFatal, reason: strings.TrimPrefix(line, ">FATAL:")}
	case strings.HasPrefix(line, "ENTER PASSWORD:"):
		return mgmtEvent{kind: evPasswordPrompt}
	case strings.HasPrefix(line, "SUCCESS: password is correct"):
		return mgmtEvent{kind: evPasswordOK}
	}
	return mgmtEvent{}
}

// parsePushReply extracts pushed DNS servers and whether an IPv6 address was pushed from the
// openvpn log (the management interface does not expose PUSH_REPLY; --route-nopull makes
// openvpn refuse dhcp-option itself, spike S-3).
func parsePushReply(log string) (dns []netip.Addr, ipv6 bool) {
	i := strings.LastIndex(log, "PUSH_REPLY,")
	if i < 0 {
		return nil, false
	}
	reply := log[i+len("PUSH_REPLY,"):]
	if j := strings.IndexAny(reply, "'\n"); j >= 0 {
		reply = reply[:j]
	}
	for _, opt := range strings.Split(reply, ",") {
		f := strings.Fields(opt)
		switch {
		case len(f) == 3 && f[0] == "dhcp-option" && f[1] == "DNS":
			if a, err := netip.ParseAddr(f[2]); err == nil {
				dns = append(dns, a)
			}
		case len(f) >= 2 && f[0] == "ifconfig-ipv6":
			ipv6 = true
		}
	}
	return dns, ipv6
}
