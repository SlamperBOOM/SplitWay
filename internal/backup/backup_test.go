package backup

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"testing"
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

func TestOpenNewerVersion(t *testing.T) {
	file, _ := Seal([]byte("{}"), pw)
	var env map[string]any
	_ = json.Unmarshal(file, &env)
	env["version"] = 2
	newer, _ := json.Marshal(env)
	if _, err := Open(newer, pw); !errors.Is(err, ErrNewer) {
		t.Fatalf("err %v, want ErrNewer", err)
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
	golden := filepath.Join("testdata", "golden.cvpnbackup")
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
