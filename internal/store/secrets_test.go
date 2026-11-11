package store

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// xorProtector stands in for DPAPI in unit tests.
type xorProtector struct{}

func (xorProtector) Protect(b []byte) ([]byte, error)   { return xor(b), nil }
func (xorProtector) Unprotect(b []byte) ([]byte, error) { return xor(b), nil }

func xor(b []byte) []byte {
	out := make([]byte, len(b))
	for i := range b {
		out[i] = b[i] ^ 0x5a
	}
	return out
}

func TestSecretsRoundTrip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "secrets")
	var secured string
	s := &Secrets{Dir: dir, P: xorProtector{}, Secure: func(d string) error { secured = d; return nil }}
	ref, err := s.Put(map[string]string{"privateKey": "yAnz5TF+lXXJte14tji3zlMNq+hd2rYUIgJBgB3fBmk="})
	if err != nil {
		t.Fatal(err)
	}
	if secured != dir {
		t.Fatalf("secrets dir not secured (got %q)", secured)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, ref+".bin"))
	if bytes.Contains(raw, []byte("yAnz5TF")) {
		t.Fatal("secret stored in plain text")
	}
	got, err := s.Get(ref)
	if err != nil || got["privateKey"] != "yAnz5TF+lXXJte14tji3zlMNq+hd2rYUIgJBgB3fBmk=" {
		t.Fatalf("Get = %v, %v", got, err)
	}
	if err := s.Delete(ref); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ref); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("after delete err = %v", err)
	}
	if err := s.Delete(ref); err != nil {
		t.Fatalf("second delete: %v", err)
	}
}

func TestSecretsRejectBadRef(t *testing.T) {
	s := &Secrets{Dir: t.TempDir(), P: xorProtector{}}
	for _, ref := range []string{"", "../profiles", `..\x`, "abc"} {
		if _, err := s.Get(ref); err == nil || !strings.Contains(err.Error(), "invalid secret ref") {
			t.Fatalf("ref %q: err = %v", ref, err)
		}
		if err := s.Delete(ref); err == nil {
			t.Fatalf("delete ref %q accepted", ref)
		}
	}
}
