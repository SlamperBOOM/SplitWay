package logging

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	wgKey    = "yAnz5TF+lXXJte14tji3zlMNq+hd2rYUIgJBgB3fBmk="
	vlessURL = "vless://3f1c2a8e-1111-2222-3333-444455556666@example.com:443?security=reality#name"
	pemKey   = "-----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBgkqhkiG9w0BAQEFAASC\n-----END PRIVATE KEY-----"
)

func TestLoggerRedacts(t *testing.T) {
	cases := []struct {
		name   string
		log    func(l interface{ Info(string, ...any) })
		secret string
	}{
		{"private key attr", func(l interface{ Info(string, ...any) }) { l.Info("import", "privateKey", "anything") }, "anything"},
		{"password attr", func(l interface{ Info(string, ...any) }) { l.Info("auth", "password", "hunter2") }, "hunter2"},
		{"token attr", func(l interface{ Info(string, ...any) }) { l.Info("auth", "Token", "tok-123") }, "tok-123"},
		{"key-shaped value", func(l interface{ Info(string, ...any) }) { l.Info("peer", "detail", "PublicKey = "+wgKey) }, wgKey},
		{"key in message", func(l interface{ Info(string, ...any) }) { l.Info("bad line PrivateKey = " + wgKey) }, wgKey},
		{"share link", func(l interface{ Info(string, ...any) }) { l.Info("import", "content", vlessURL) }, "3f1c2a8e-1111"},
		{"pem block", func(l interface{ Info(string, ...any) }) { l.Info("ovpn", "content", pemKey) }, "MIIEvQIBADANBgkqhkiG9w0BAQEFAASC"},
		{"password pair", func(l interface{ Info(string, ...any) }) { l.Info("cfg", "line", "auth password=topsecret x") }, "topsecret"},
		{"rule list", func(l interface{ Info(string, ...any) }) {
			l.Info("apply", "rules", []string{"bank.example.com", "10.0.0.0/8"})
		}, "bank.example.com"},
		{"destination list", func(l interface{ Info(string, ...any) }) {
			l.Info("apply", "targets", []string{"secret-site.example"})
		}, "secret-site.example"},
		{"error value", func(l interface{ Info(string, ...any) }) {
			l.Info("fail", "err", errors.New("handshake: PrivateKey="+wgKey))
		}, wgKey},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			tc.log(New(&buf, "info"))
			out := buf.String()
			if out == "" {
				t.Fatal("nothing logged")
			}
			if strings.Contains(out, tc.secret) {
				t.Fatalf("secret leaked: %s", out)
			}
		})
	}
}

func TestLoggerKeepsHarmlessFields(t *testing.T) {
	var buf bytes.Buffer
	New(&buf, "info").Info("connected", "profile", "Home", "rules", []string{"a", "b", "c"})
	out := buf.String()
	if !strings.Contains(out, "Home") || !strings.Contains(out, "3 items") {
		t.Fatalf("expected profile name and list count: %s", out)
	}
}

func TestLevel(t *testing.T) {
	var buf bytes.Buffer
	l := New(&buf, "info")
	l.Debug("hidden")
	if buf.Len() != 0 {
		t.Fatal("debug logged at info level")
	}
	l = New(&buf, "debug")
	l.Debug("shown")
	if !strings.Contains(buf.String(), "shown") {
		t.Fatal("debug not logged at debug level")
	}
}

func TestRotatingFile(t *testing.T) {
	dir := t.TempDir()
	f, err := OpenRotating(dir, "svc.log", 64, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	line := []byte(strings.Repeat("x", 40) + "\n")
	for range 5 {
		if _, err := f.Write(line); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"svc.log", "svc.log.1", "svc.log.2"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("%s missing: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "svc.log.3")); err == nil {
		t.Fatal("kept more than 2 backups")
	}
}
