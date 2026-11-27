package windows

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestKillByPath(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "stale-engine.exe")
	if out, err := exec.Command("go", "build", "-o", exe, "customvpnclient/tests/fakeengine").CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	other := filepath.Join(dir, "other.exe")
	b, _ := os.ReadFile(exe)
	if err := os.WriteFile(other, b, 0o700); err != nil {
		t.Fatal(err)
	}
	stale := exec.Command(exe, "hang")
	keep := exec.Command(other, "hang")
	if err := stale.Start(); err != nil {
		t.Fatal(err)
	}
	if err := keep.Start(); err != nil {
		t.Fatal(err)
	}
	defer keep.Process.Kill() //nolint:errcheck

	n, err := KillByPath(filepath.Join(dir, "STALE-ENGINE.EXE")) // case-insensitive, like Windows paths
	if err != nil || n != 1 {
		t.Fatalf("killed %d, err %v", n, err)
	}
	done := make(chan struct{})
	go func() { _ = stale.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("stale process still running")
	}
	if keep.ProcessState != nil {
		t.Fatal("process with another path was killed")
	}
}
