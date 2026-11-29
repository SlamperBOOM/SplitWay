package logging

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExportOrdersRedactsAndTrims(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string, age time.Duration) {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		mt := time.Now().Add(-age)
		_ = os.Chtimes(p, mt, mt)
	}
	write("vpnsvc.log.1", "old line\n", 2*time.Hour)
	write("vpnsvc.log", "new line private_key="+wgKey+"\n", time.Hour)
	write("crash.log", "panic: boom", 0)
	write("notes.txt", "not a log", 0)

	got, err := Export(dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	want := "=== vpnsvc.log.1 ===\nold line\n=== vpnsvc.log ===\nnew line private_key=[REDACTED]\n=== crash.log ===\npanic: boom\n"
	if got != want {
		t.Fatalf("Export =\n%s\nwant\n%s", got, want)
	}

	got, _ = Export(dir, 40) // keeps only whole trailing lines
	if strings.Contains(got, "old line") || !strings.HasSuffix(got, "=== crash.log ===\npanic: boom\n") || strings.HasPrefix(got, "ne line") {
		t.Fatalf("trimmed Export = %q", got)
	}
}
