package windows

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	win "golang.org/x/sys/windows"
)

func TestDPAPIRoundTrip(t *testing.T) {
	plain := []byte("password=hunter2")
	enc, err := DPAPI{}.Protect(plain)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(enc, plain) {
		t.Fatal("ciphertext contains plaintext")
	}
	dec, err := DPAPI{}.Unprotect(enc)
	if err != nil || !bytes.Equal(dec, plain) {
		t.Fatalf("Unprotect = %q, %v", dec, err)
	}
	if _, err := (DPAPI{}).Unprotect([]byte("garbage")); err == nil {
		t.Fatal("garbage decrypted")
	}
}

func TestSecureDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "secrets")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := SecureDir(dir); err != nil {
		t.Skipf("cannot set DACL here (needs ownership): %v", err)
	}
	sd, err := win.GetNamedSecurityInfo(dir, win.SE_FILE_OBJECT, win.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	s := sd.String()
	if !strings.Contains(s, "D:P") || !strings.Contains(s, ";;;SY)") || !strings.Contains(s, ";;;BA)") {
		t.Fatalf("DACL = %s", s)
	}
	for _, forbidden := range []string{";;;BU)", ";;;WD)", ";;;AU)", ";;;IU)"} {
		if strings.Contains(s, forbidden) {
			t.Fatalf("DACL grants %s: %s", forbidden, s)
		}
	}
}
