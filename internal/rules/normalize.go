package rules

import (
	"errors"
	"fmt"
	"net/netip"
	"path"
	"runtime"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Normalize validates r per kind and returns it in canonical form: lowercase domain without
// trailing dot, canonical IP, CIDR with masked host bits, clean absolute app path.
func Normalize(r Rule) (Rule, error) {
	if err := validateComment(r.Comment); err != nil {
		return r, err
	}
	v := strings.TrimSpace(r.Value)
	var err error
	switch r.Kind {
	case Domain:
		if strings.Contains(v, "*") {
			return r, errors.New(`wildcard must start with "*." (use kind domainWildcard)`)
		}
		v, err = normalizeHost(v)
	case DomainWildcard:
		rest, ok := strings.CutPrefix(v, "*.")
		if !ok {
			return r, errors.New(`wildcard must start with "*."`)
		}
		rest, err = normalizeHost(rest)
		v = "*." + rest
	case IP:
		var a netip.Addr
		a, err = netip.ParseAddr(v)
		if err != nil || a.Zone() != "" {
			return r, fmt.Errorf("invalid IP address %q", r.Value)
		}
		v = a.Unmap().String()
	case CIDR:
		var p netip.Prefix
		p, err = netip.ParsePrefix(v)
		if err != nil {
			return r, fmt.Errorf("invalid CIDR prefix %q", r.Value)
		}
		if p.Bits() == 0 {
			return r, errors.New("/0 is rejected (use mode off to tunnel everything)")
		}
		v = p.Masked().String()
	case App:
		if IsUnixApp(v) {
			if v != r.Value || len(v) >= 4096 || path.Clean(v) != v || v == "/" || strings.HasSuffix(v, " (deleted)") || !utf8.ValidString(v) || strings.IndexFunc(v, unicode.IsControl) >= 0 {
				return r, errors.New("invalid absolute executable path")
			}
		} else {
			v, err = normalizeAppPath(v)
		}
	default:
		return r, fmt.Errorf("unknown rule kind %q", r.Kind)
	}
	if err != nil {
		return r, err
	}
	if r.Source != "" && !presetID.MatchString(r.Source) {
		return r, fmt.Errorf("invalid preset id %q", r.Source)
	}
	return Rule{Kind: r.Kind, Value: v, Comment: r.Comment, Source: r.Source}, nil
}

func validateComment(comment string) error {
	if utf8.RuneCountInString(comment) > 200 {
		return errors.New("comment longer than 200 characters")
	}
	if strings.ContainsAny(comment, "\r\n\t") {
		return errors.New("comment must be a single line")
	}
	return nil
}

// normalizeHost validates an RFC 1123 hostname and lowercases it.
func normalizeHost(h string) (string, error) {
	h = strings.ToLower(strings.TrimSuffix(h, "."))
	if h == "" {
		return "", errors.New("invalid hostname: empty")
	}
	for _, c := range h {
		if c > 127 {
			return "", errors.New("non-ASCII hostname; use the punycode form (xn--...)")
		}
	}
	if len(h) > 253 {
		return "", errors.New("hostname too long (max 253 characters)")
	}
	if _, err := netip.ParseAddr(h); err == nil {
		return "", fmt.Errorf("%q is an IP address; use kind ip", h)
	}
	labels := strings.Split(h, ".")
	if last := labels[len(labels)-1]; last != "" && strings.Trim(last, "0123456789") == "" {
		return "", fmt.Errorf("invalid hostname %q: last label is numeric (and it is not a valid IP address)", h)
	}
	for _, label := range labels {
		if len(label) > 63 {
			return "", fmt.Errorf("invalid hostname: label too long (max 63): %q", label)
		}
		if !validLabel(label) {
			return "", fmt.Errorf("invalid hostname %q", h)
		}
	}
	return h, nil
}

func validLabel(l string) bool {
	if l == "" || l[0] == '-' || l[len(l)-1] == '-' {
		return false
	}
	for i := 0; i < len(l); i++ {
		c := l[i]
		alnum := c >= 'a' && c <= 'z' || c >= '0' && c <= '9'
		if !alnum && c != '-' {
			return false
		}
	}
	return true
}

// IsUnixApp distinguishes Linux executable paths from legacy Windows paths,
// including UNC paths starting with two forward slashes. The macOS test host
// runs the same portable rule compiler as Linux.
func IsUnixApp(value string) bool {
	return (runtime.GOOS == "linux" || runtime.GOOS == "darwin") && strings.HasPrefix(value, "/") && !strings.HasPrefix(value, "//")
}

// normalizeAppPath accepts an absolute drive (C:\...) or UNC (\\server\share\...) path to an
// .exe and returns it cleaned with backslashes. Case is kept; Key compares case-insensitively.
// Explorer's "Copy as path" wraps the path in quotes; Windows file names never contain them.
func normalizeAppPath(p string) (string, error) {
	p = strings.ReplaceAll(strings.Trim(p, `"`), "/", `\`)
	var prefix, rest string
	switch {
	case len(p) >= 3 && isLetter(p[0]) && p[1] == ':' && p[2] == '\\':
		prefix, rest = p[:3], p[3:]
	case strings.HasPrefix(p, `\\`) && !strings.HasPrefix(p, `\\?`) && !strings.HasPrefix(p, `\\.`):
		prefix, rest = `\\`, p[2:]
	default:
		return "", errors.New("relative path not allowed; use an absolute path such as C:\\Program Files\\App\\app.exe")
	}
	var parts []string
	for _, seg := range strings.Split(rest, `\`) {
		switch seg {
		case "", ".":
		case "..":
			if len(parts) > 0 {
				parts = parts[:len(parts)-1]
			}
		default:
			parts = append(parts, seg)
		}
	}
	out := prefix + strings.Join(parts, `\`)
	if len(parts) == 0 || !strings.HasSuffix(strings.ToLower(out), ".exe") || strings.HasSuffix(p, `\`) {
		return "", errors.New(`application path must end with ".exe"`)
	}
	return out, nil
}

func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }
