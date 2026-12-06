package rules

import "testing"

func TestHostOf(t *testing.T) {
	for in, want := range map[string]string{
		"youtube.com":                             "youtube.com",
		"  YouTube.com  ":                         "youtube.com",
		"https://www.youtube.com/":                "www.youtube.com",
		"https://www.youtube.com/watch?v=abc#t=1": "www.youtube.com",
		"http://user:pw@example.org:8080/a/b":     "example.org",
		"youtube.com/feed/":                       "youtube.com",
		"example.com:443":                         "example.com",
		"wss://chat.example.net/socket":           "chat.example.net",
		"https://госуслуги.рф/":                   "xn--c1aapkosapc.xn--p1ai",
		"https://192.0.2.10/admin":                "192.0.2.10",
		"http://[2001:db8::1]:8443/":              "2001:db8::1",
		"2001:db8::1":                             "2001:db8::1",
		"198.51.100.7":                            "198.51.100.7",
		"":                                        "",
		"https://":                                "https://",
		"not a host at all":                       "not a host at all",
	} {
		if got := HostOf(in); got != want {
			t.Errorf("HostOf(%q) = %q, want %q", in, got, want)
		}
	}
}
