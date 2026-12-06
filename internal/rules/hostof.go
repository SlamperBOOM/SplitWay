package rules

import (
	"net/netip"
	"net/url"
	"strings"

	"golang.org/x/net/idna"
)

// HostOf returns the host a pasted link names, so "Check where a site goes" accepts what people
// copy from a browser: "https://www.youtube.com/watch?v=x" gives "www.youtube.com", an IPv6 URL
// gives the bare address, a Unicode domain its punycode form. Anything that does not parse as a
// link comes back trimmed but otherwise unchanged, for Normalize to judge.
func HostOf(s string) string {
	s = strings.TrimSpace(s)
	if _, err := netip.ParseAddr(s); err == nil || s == "" {
		return s // a bare IPv6 address would not survive the "http://" prefix
	}
	link := s
	if !strings.Contains(link, "://") {
		link = "http://" + link
	}
	u, err := url.Parse(link)
	if err != nil || u.Hostname() == "" {
		return s
	}
	host := u.Hostname()
	if a, err := idna.Lookup.ToASCII(host); err == nil {
		host = a
	}
	return host
}
