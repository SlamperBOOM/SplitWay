package profile

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Share links (003 US10, contracts/sharelinks.md): each valid/<case>.txt has its expected parse
// in valid/<case>.json (go test -update rewrites them); each invalid/<case>.txt starts with the
// "# expect:" line its error must contain.
const sharelinks = "../../tests/testdata/sharelinks"

func TestShareLinkGolden(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join(sharelinks, "valid", "*.txt"))
	if len(files) < 8 {
		t.Fatalf("expected share-link samples, found %d", len(files))
	}
	protos := map[Protocol]bool{}
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			content, _ := readSample(t, f)
			p, err := Parse(content, "")
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			protos[p.Protocol] = true
			settings, err := json.MarshalIndent(p.Settings, "  ", "  ")
			if err != nil {
				t.Fatal(err)
			}
			if n := len(p.Secrets); n != 1 && (p.Protocol != Hysteria2 || n != 2) {
				t.Errorf("secrets %v, want one (Hysteria2 with obfs: two)", keysOf(p.Secrets))
			}
			for k, v := range p.Secrets {
				if v == "" || bytes.Contains(settings, []byte(v)) {
					t.Errorf("secret %s is empty or leaked into settings", k)
				}
			}
			got, _ := json.MarshalIndent(golden{p.Protocol, p.Name, settings, keysOf(p.Secrets)}, "", "  ")
			gpath := strings.TrimSuffix(f, ".txt") + ".json"
			if *update {
				if err := os.WriteFile(gpath, append(got, '\n'), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(gpath)
			if err != nil {
				t.Fatalf("golden missing (run go test -update): %v", err)
			}
			if string(bytes.TrimSpace(want)) != string(got) {
				t.Errorf("golden mismatch\n got: %s\nwant: %s", got, want)
			}
		})
	}
	for _, p := range []Protocol{VLESS, VMess, Trojan, Shadowsocks, Hysteria2} {
		if !protos[p] {
			t.Errorf("no valid sample for %s", p)
		}
	}
}

func keysOf(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func TestShareLinkInvalid(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join(sharelinks, "invalid", "*.txt"))
	if len(files) < 10 {
		t.Fatalf("expected rejected samples, found %d", len(files))
	}
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			content, expect := readSample(t, f)
			if expect == "" {
				t.Fatal("sample has no '# expect:' line")
			}
			_, err := Parse(content, "")
			var inv *InvalidError
			if !errors.As(err, &inv) {
				t.Fatalf("err = %v, want *InvalidError", err)
			}
			if !strings.Contains(err.Error(), expect) {
				t.Fatalf("err = %q, want it to contain %q", err, expect)
			}
		})
	}
}

// The secrets of a link never show up in an error message.
func TestShareLinkErrorsHideSecrets(t *testing.T) {
	for _, link := range []string{
		"vless://3f1c2a8e-1111-2222-3333-444455556666@203.0.113.10:443?type=xhttp",
		"trojan://hunter2-secret@203.0.113.30:0?security=tls",
		"ss://YWVzLTI1Ni1jZmI6aHVudGVyMi1zZWNyZXQ@203.0.113.40:8388", // aes-256-cfb:hunter2-secret
		"hysteria2://hunter2-secret@203.0.113.50:443?obfs=gfw&obfs-password=hunter2-obfs",
		"hy2://hunter2-secret@203.0.113.50:443,5000-6000",
	} {
		_, err := Parse(link, "")
		if err == nil {
			t.Fatalf("%s accepted", link)
		}
		if strings.Contains(err.Error(), "hunter2") || strings.Contains(err.Error(), "3f1c2a8e") {
			t.Errorf("error shows a secret: %v", err)
		}
	}
}

func TestShareLinkNameFallback(t *testing.T) {
	p, err := Parse("trojan://pw@203.0.113.30:443", "office.txt")
	if err != nil || p.Name != "office" {
		t.Fatalf("name %q %v, want the file name", p.Name, err)
	}
	p, err = Parse("trojan://pw@203.0.113.30:443", "")
	if err != nil || p.Name != "Trojan" {
		t.Fatalf("name %q %v, want the protocol name", p.Name, err)
	}
	long := strings.Repeat("я", 70)
	p, err = Parse("trojan://pw@203.0.113.30:443#"+long, "")
	if err != nil || len([]rune(p.Name)) != 64 {
		t.Fatalf("name of %d runes %v, want 64", len([]rune(p.Name)), err)
	}
}

func TestProxyProfileServerAndValidate(t *testing.T) {
	content, _ := readSample(t, filepath.Join(sharelinks, "valid", "vless-tls-ws.txt"))
	parsed, err := Parse(content, "")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(parsed.Settings)
	p := Profile{Name: parsed.Name, Protocol: parsed.Protocol, Settings: b}
	if p.Server() != "proxy.example.com:443" || p.Host() != "proxy.example.com" {
		t.Errorf("server %q host %q", p.Server(), p.Host())
	}
	if err := Validate(p, parsed.Secrets); err != nil {
		t.Errorf("Validate: %v", err)
	}
	if err := Validate(p, map[string]string{}); err == nil {
		t.Error("a VLESS profile without its UUID validated")
	}
}
