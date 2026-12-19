package selfupdate

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLockExecutable(t *testing.T) {
	root := t.TempDir()
	parent := filepath.Join(root, "version")
	if err := os.Mkdir(parent, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(parent, Installer)
	if err := os.WriteFile(path, []byte("package"), 0600); err != nil {
		t.Fatal(err)
	}
	locked, err := LockExecutable(path)
	var denied *os.PathError
	if errors.As(err, &denied) && errors.Is(err, os.ErrPermission) && strings.HasPrefix(root, denied.Path+string(filepath.Separator)) {
		// AppContainer can deny C:\Users even when it grants our temp subtree.
		// Exercise the same handles from this test's own private directory.
		t.Logf("access denied above test root (%s), testing local subtree", denied.Path)
		locked, err = lockBelow(root, filepath.Join("version", Installer))
	}
	if err != nil {
		t.Fatal(err)
	}
	defer locked.Close()
	data, err := io.ReadAll(locked)
	if err != nil || string(data) != "package" {
		t.Fatalf("read locked installer: %q, %v", data, err)
	}
	if err := os.WriteFile(path, []byte("modified"), 0600); err == nil {
		t.Fatal("modified locked executable")
	}
	if err := os.Rename(path, path+".moved"); err == nil {
		t.Fatal("renamed locked executable")
	}
	if err := os.Rename(parent, parent+".moved"); err == nil {
		t.Fatal("renamed parent of locked executable")
	}
	if err := locked.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("modified"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+".moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(parent, parent+".moved"); err != nil {
		t.Fatal(err)
	}
}

func TestLockExecutableInvalidPath(t *testing.T) {
	dir := t.TempDir()
	for _, path := range []string{Installer, dir, filepath.Join(dir, "missing.exe"), filepath.Join(dir, Installer) + ":stream"} {
		if f, err := LockExecutable(path); err == nil {
			f.Close()
			t.Fatalf("accepted %q", path)
		}
	}
	if err := os.Rename(dir, dir+".moved"); err != nil {
		t.Fatal(err)
	}
}
