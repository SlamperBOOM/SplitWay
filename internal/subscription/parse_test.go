package subscription

import (
	"encoding/base64"
	"net/http"
	"strings"
	"testing"

	"splitway/internal/profile"
)

// Fake links only: documentation addresses, a made-up UUID and passwords.
const (
	linkVLESS  = "vless://3f1c2a8e-1111-2222-3333-444455556666@203.0.113.10:443?security=tls&sni=a.example.com&type=ws&path=%2Fws#Amsterdam"
	linkTrojan = "trojan://fake-trojan-password@203.0.113.30:443?security=tls#Berlin"
	linkSS     = "ss://YWVzLTI1Ni1nY206ZmFrZS1zcy1wYXNzd29yZA@203.0.113.40:8388#Paris" // aes-256-gcm:fake-ss-password
	linkTUIC   = "tuic://fake@203.0.113.51:443?sni=h.example.com#Tokyo"
)

var plain = strings.Join([]string{linkVLESS, linkTrojan, linkSS, linkTUIC}, "\n")

func TestParseBodyEncodings(t *testing.T) {
	std := base64.StdEncoding.EncodeToString([]byte(plain))
	for name, body := range map[string]string{
		"plain":           plain,
		"plain CRLF":      strings.ReplaceAll(plain, "\n", "\r\n") + "\r\n",
		"base64 std":      std,
		"base64 unpadded": base64.RawStdEncoding.EncodeToString([]byte(plain)),
		"base64 url":      base64.URLEncoding.EncodeToString([]byte(plain)),
		"base64 wrapped":  std[:40] + "\n" + std[40:] + "\n",
	} {
		t.Run(name, func(t *testing.T) {
			c, err := Parse([]byte(body), http.Header{})
			if err != nil {
				t.Fatal(err)
			}
			if len(c.Profiles) != 3 || len(c.Rejected) != 1 {
				t.Fatalf("%d profiles, %d rejected, want 3 and 1", len(c.Profiles), len(c.Rejected))
			}
			got := []string{}
			for _, p := range c.Profiles {
				got = append(got, p.Name+"/"+string(p.Protocol))
			}
			if strings.Join(got, ",") != "Amsterdam/vless,Berlin/trojan,Paris/shadowsocks" {
				t.Errorf("profiles %v", got)
			}
			r := c.Rejected[0]
			if r.Name != "Tokyo" || !strings.Contains(r.Reason, "tuic: protocol not supported") {
				t.Errorf("rejected %+v", r)
			}
		})
	}
}

func TestParseRejectedReasons(t *testing.T) {
	body := strings.Join([]string{
		"# comment line, ignored",
		"happ://crypt3/AAAAAAAA",
		"vless://3f1c2a8e-1111-2222-3333-444455556666@203.0.113.10:443?type=xhttp",
		linkTrojan,
		"",
	}, "\n")
	c, err := Parse([]byte(body), http.Header{})
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Profiles) != 1 || len(c.Rejected) != 2 {
		t.Fatalf("%d profiles, %d rejected", len(c.Profiles), len(c.Rejected))
	}
	if c.Rejected[0].Reason != "encrypted Happ links are not supported" {
		t.Errorf("happ reason %q", c.Rejected[0].Reason)
	}
	if !strings.Contains(c.Rejected[1].Reason, "transport xhttp is not supported") || c.Rejected[1].Name != "line 3" {
		t.Errorf("xhttp rejected %+v", c.Rejected[1])
	}
	for _, r := range c.Rejected {
		if strings.Contains(r.Name+r.Reason, "3f1c2a8e") {
			t.Errorf("rejected entry shows the user id: %+v", r)
		}
	}
}

func TestParseHeaders(t *testing.T) {
	for _, c := range []struct {
		name               string
		h                  http.Header
		title              string
		hours              int
		up, down, total, x int64
	}{
		{"defaults", http.Header{}, "", 24, 0, 0, 0, 0},
		{"plain title", http.Header{"Profile-Title": {" My VPN "}, "Profile-Update-Interval": {"12"}}, "My VPN", 12, 0, 0, 0, 0},
		{"base64 title", http.Header{"Profile-Title": {"base64:" + base64.StdEncoding.EncodeToString([]byte("Мой VPN"))}}, "Мой VPN", 24, 0, 0, 0, 0},
		{"interval minimum", http.Header{"Profile-Update-Interval": {"0"}}, "", 1, 0, 0, 0, 0},
		{"interval junk", http.Header{"Profile-Update-Interval": {"soon"}}, "", 24, 0, 0, 0, 0},
		{"userinfo", http.Header{"Subscription-Userinfo": {"upload=1024; download=2048;total=10737418240; expire=1767225600"}}, "", 24, 1024, 2048, 10737418240, 1767225600},
		{"userinfo partial", http.Header{"Subscription-Userinfo": {"upload=5; total=abc"}}, "", 24, 5, 0, 0, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := Parse([]byte(linkTrojan), c.h)
			if err != nil {
				t.Fatal(err)
			}
			u := got.Usage
			if got.Title != c.title || got.IntervalHours != c.hours || u.Upload != c.up || u.Download != c.down || u.Total != c.total || u.Expire != c.x {
				t.Errorf("got %q %dh %+v", got.Title, got.IntervalHours, u)
			}
		})
	}
}

func TestParseRefuses(t *testing.T) {
	big := strings.Repeat(linkTrojan+"\n", MaxBody/len(linkTrojan)+1)
	for name, body := range map[string]string{
		"over 1 MiB":   big,
		"no links":     "proxies:\n  - name: a\n    type: vless\n",
		"empty":        "",
		"not UTF-8":    "vless://\xff\xfe",
		"only invalid": "tuic://x@203.0.113.1:443",
	} {
		c, err := Parse([]byte(body), http.Header{})
		if name == "only invalid" {
			// Keep the diagnostics but never interpret them as an empty replacement.
			if err == nil || len(c.Rejected) != 1 {
				t.Errorf("%s: %v %+v", name, err, c)
			}
			continue
		}
		if err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestValidateURL(t *testing.T) {
	for in, want := range map[string]string{
		" https://sub.example.com/api/sub/abc ":        "https://sub.example.com/api/sub/abc",
		"happ://add/https://sub.example.com/api/sub/x": "https://sub.example.com/api/sub/x",
	} {
		if got, err := ValidateURL(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for in, want := range map[string]string{
		"http://sub.example.com/x": "only https://",
		"happ://crypt3/AAAA":       "encrypted Happ links are not supported",
		"https:///nohost":          "only https://",
		"ftp://sub.example.com":    "only https://",
		"https://a b.example.com/": "only https://",
	} {
		if _, err := ValidateURL(in); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", in, err, want)
		}
	}
}

// Hysteria2 links (T145) come through like the other proxy protocols.
func TestParseHysteria2(t *testing.T) {
	c, err := Parse([]byte("hy2://fake-hy2-password@203.0.113.50:443?sni=h.example.com#Oslo"), http.Header{})
	if err != nil || len(c.Profiles) != 1 || c.Profiles[0].Protocol != profile.Hysteria2 || c.Profiles[0].Name != "Oslo" {
		t.Fatalf("content %+v, err %v", c, err)
	}
}

func TestEmptyUsage(t *testing.T) {
	c, err := Parse(nil, http.Header{"Subscription-Userinfo": {"expire=99"}})
	if err == nil || c.Usage.Expire != 99 {
		t.Fatalf("%+v %v", c, err)
	}
}
