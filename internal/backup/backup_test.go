package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var update = flag.Bool("update", false, "rewrite the golden file")

const pw = "correct horse battery"

func TestSealOpenRoundTrip(t *testing.T) {
	plain := []byte(`{"profiles":[{"secrets":{"PrivateKey":"fake"}}]}`)
	file, err := Seal(plain, pw)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(file, []byte("PrivateKey")) || bytes.Contains(file, []byte("fake")) {
		t.Fatal("plaintext visible in the file")
	}
	got, err := Open(file, pw)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("open = %q, %v", got, err)
	}
	again, _ := Seal(plain, pw)
	if bytes.Equal(file, again) {
		t.Fatal("two seals gave the same file: salt or nonce not random")
	}
}

func TestOpenWrongPassword(t *testing.T) {
	file, _ := Seal([]byte("{}"), pw)
	if _, err := Open(file, "correct horse battery!"); !errors.Is(err, ErrPassword) {
		t.Fatalf("err %v, want ErrPassword", err)
	}
}

// Any single changed byte is reported as damage, never as a wrong password or success.
func TestOpenDamaged(t *testing.T) {
	file, _ := Seal([]byte(`{"a":1}`), pw)
	for i := range file {
		bad := bytes.Clone(file)
		bad[i] ^= 0x01
		if _, err := Open(bad, pw); !errors.Is(err, ErrDamaged) {
			t.Fatalf("byte %d (%q) changed: err %v, want ErrDamaged", i, file[i], err)
		}
	}
	if _, err := Open(file[:len(file)/2], pw); !errors.Is(err, ErrDamaged) {
		t.Fatalf("truncated: %v", err)
	}
}

// withVersion re-seals the envelope of file with another format version and a matching digest.
func withVersion(t *testing.T, file []byte, v int) []byte {
	t.Helper()
	var e envelope
	if err := json.Unmarshal(file, &e); err != nil {
		t.Fatal(err)
	}
	e.Version = v
	e.SHA256 = e.digest()
	out, _ := json.Marshal(e)
	return out
}

func TestOpenOtherVersions(t *testing.T) {
	file, _ := Seal([]byte("{}"), pw)
	if _, err := Open(withVersion(t, file, version+1), pw); !errors.Is(err, ErrNewer) {
		t.Fatalf("newer: err %v, want ErrNewer", err)
	}
	if _, err := Open(withVersion(t, file, 1), pw); !errors.Is(err, ErrOlder) {
		t.Fatalf("older: err %v, want ErrOlder", err)
	}
	// A real file of format 1 (feature 003) is refused as older (004 FR-011).
	old, err := os.ReadFile(filepath.Join("testdata", "golden-v1.cvpnbackup"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(old, pw); !errors.Is(err, ErrOlder) || err.Error() != "This backup is from an older version of Splitway and cannot be restored." {
		t.Fatalf("format 1 file: %v", err)
	}
}

func TestSealShortPassword(t *testing.T) {
	if _, err := Seal([]byte("{}"), "123456789"); !errors.Is(err, ErrShortPassword) {
		t.Fatalf("9 characters: %v", err)
	}
	if _, err := Seal([]byte("{}"), "пароль1234"); err != nil { // 10 characters, 16 bytes
		t.Fatalf("10 Cyrillic characters refused: %v", err)
	}
}

// The format is fixed: a file made with this salt and nonce never changes (golden), and the
// golden file still opens.
func TestGolden(t *testing.T) {
	old := random
	random = bytes.NewReader(bytes.Repeat([]byte{0x42}, 64))
	defer func() { random = old }()
	file, err := Seal([]byte(`{"createdAt":"2026-12-06T00:00:00Z"}`), pw)
	if err != nil {
		t.Fatal(err)
	}
	golden := filepath.Join("testdata", "golden.splitway-backup")
	if *update {
		_ = os.MkdirAll("testdata", 0o755)
		if err := os.WriteFile(golden, file, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(file, want) {
		t.Fatalf("format changed:\n got %s\nwant %s", file, want)
	}
	if plain, err := Open(want, pw); err != nil || string(plain) != `{"createdAt":"2026-12-06T00:00:00Z"}` {
		t.Fatalf("golden opens to %q, %v", plain, err)
	}
}

func TestKDFBudgetSharedByExportAndImport(t *testing.T) {
	file, err := os.ReadFile(filepath.Join("testdata", "golden.splitway-backup"))
	if err != nil {
		t.Fatal(err)
	}
	kdfSlot <- struct{}{}
	func() {
		defer func() { <-kdfSlot }()
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		done := make(chan error, 2)
		go func() { _, err := SealContext(ctx, []byte("{}"), pw); done <- err }()
		go func() { _, err := OpenContext(ctx, file, pw); done <- err }()
		for range 2 {
			select {
			case err := <-done:
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("expected blocked derivation, got %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("cancellation did not unblock derivation")
			}
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if _, err := OpenContext(ctx, file, "wrong password"); !errors.Is(err, ErrPassword) {
		t.Fatalf("bad password %v", err)
	}
	if _, err := OpenContext(ctx, file, pw); err != nil {
		t.Fatalf("budget not returned %v", err)
	}
}

func TestKDFRejectsExcessiveCost(t *testing.T) {
	file, err := os.ReadFile(filepath.Join("testdata", "golden.splitway-backup"))
	if err != nil {
		t.Fatal(err)
	}
	var e envelope
	if err := json.Unmarshal(file, &e); err != nil {
		t.Fatal(err)
	}
	e.KDF.MKiB = 64*1024 + 1
	e.SHA256 = e.digest()
	file, err = json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(file, pw); !errors.Is(err, ErrDamaged) {
		t.Fatalf("excessive cost accepted: %v", err)
	}
}
