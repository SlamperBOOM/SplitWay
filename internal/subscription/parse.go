// Package subscription fetches Happ-style subscriptions (003 US11): a list of share links behind
// an https URL, with the title, refresh interval and traffic in response headers.
package subscription

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"splitway/internal/profile"
)

// MaxBody is the largest subscription body accepted.
const MaxBody = 1 << 20

// Usage is the provider's subscription-userinfo header: bytes, and expire as Unix seconds.
type Usage struct {
	Upload   int64 `json:"upload"`
	Download int64 `json:"download"`
	Total    int64 `json:"total"`
	Expire   int64 `json:"expire,omitempty"`
}

// Rejected is a link the client cannot run, named by its fragment or line; never the link.
type Rejected struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// Content is a parsed subscription response.
type Content struct {
	Title         string
	IntervalHours int
	Usage         Usage
	Profiles      []profile.Parsed
	Rejected      []Rejected
}

// Parse reads a subscription body (base64 or plain, one link per line) and its headers. Links the
// client cannot run are listed in Rejected; at least one supported profile is required.
func Parse(body []byte, h http.Header) (Content, error) {
	if len(body) > MaxBody {
		return Content{}, errors.New("the subscription exceeds 1 MiB")
	}
	if !utf8.Valid(body) {
		return Content{}, errors.New("the subscription is not text")
	}
	text := string(body)
	if b, ok := decodeBase64(strings.Join(strings.Fields(text), "")); ok && utf8.Valid(b) && strings.Contains(string(b), "://") {
		text = string(b)
	}
	c := Content{Title: title(h.Get("Profile-Title")), IntervalHours: interval(h.Get("Profile-Update-Interval")),
		Usage: usage(h.Get("Subscription-Userinfo"))}
	links := 0
	for n, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if !strings.Contains(line, "://") || strings.HasPrefix(line, "#") {
			continue
		}
		links++
		name := fmt.Sprintf("line %d", n+1)
		if _, frag, ok := strings.Cut(line, "#"); ok {
			if f, err := url.PathUnescape(frag); err == nil && strings.TrimSpace(f) != "" {
				name = strings.TrimSpace(f)
			}
		}
		if strings.HasPrefix(strings.ToLower(line), "happ://crypt") {
			c.Rejected = append(c.Rejected, Rejected{Name: name, Reason: errHappCrypt.Error()})
			continue
		}
		p, err := profile.Parse(line, "")
		var inv *profile.InvalidError
		switch {
		case errors.As(err, &inv):
			c.Rejected = append(c.Rejected, Rejected{Name: name, Reason: inv.Msg})
		case err != nil:
			c.Rejected = append(c.Rejected, Rejected{Name: name, Reason: "the link cannot be read"})
		case !p.Protocol.IsProxy():
			c.Rejected = append(c.Rejected, Rejected{Name: name, Reason: "only proxy share links are taken from a subscription"})
		default:
			c.Profiles = append(c.Profiles, p)
		}
	}
	if links == 0 {
		return c, &FetchError{Reason: ReasonEmpty, Msg: "the subscription holds no share links (Clash and sing-box formats are not supported)"}
	}
	if len(c.Profiles) == 0 {
		return c, &FetchError{Reason: ReasonRejected, Msg: fmt.Sprintf("the subscription contains no usable profiles (%d rejected)", len(c.Rejected))}
	}
	return c, nil
}

var errHappCrypt = errors.New("encrypted Happ links are not supported")

func title(v string) string {
	v = strings.TrimSpace(v)
	if b64, ok := strings.CutPrefix(v, "base64:"); ok {
		b, ok := decodeBase64(b64)
		if !ok || !utf8.Valid(b) {
			return ""
		}
		v = strings.TrimSpace(string(b))
	}
	r := []rune(v)
	return string(r[:min(len(r), 64)])
}

// interval is profile-update-interval in hours: default 24, at least 1.
func interval(v string) int {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	switch {
	case err != nil:
		return 24
	case n < 1:
		return 1
	}
	return n
}

func usage(v string) Usage {
	var u Usage
	for _, part := range strings.Split(v, ";") {
		k, val, _ := strings.Cut(strings.TrimSpace(part), "=")
		n, err := strconv.ParseInt(strings.TrimSpace(val), 10, 64)
		if err != nil || n < 0 {
			continue
		}
		switch strings.TrimSpace(k) {
		case "upload":
			u.Upload = n
		case "download":
			u.Download = n
		case "total":
			u.Total = n
		case "expire":
			u.Expire = n
		}
	}
	return u
}

// ValidateURL checks a subscription URL the user typed: https only. A Happ "happ://add/<url>"
// link is unwrapped; an encrypted "happ://crypt" one is refused.
func ValidateURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "happ://crypt") {
		return "", errHappCrypt
	}
	if strings.HasPrefix(lower, "happ://add/") {
		raw = raw[len("happ://add/"):]
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.Hostname() == "" {
		return "", errors.New("only https:// subscription URLs are supported")
	}
	return raw, nil
}

func decodeBase64(s string) ([]byte, bool) {
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			return b, true
		}
	}
	return nil, false
}
