package logging

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Export returns the log files in dir (current, rotated, and crash logs), oldest first, each
// under a "=== name ===" header, redacted (FR-020). Only the newest max bytes are kept, cut at
// a line start, so the result fits one IPC message.
func Export(dir string, max int) (string, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.log*"))
	if err != nil {
		return "", err
	}
	type file struct {
		path string
		mod  time.Time
	}
	var files []file
	for _, p := range paths {
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			files = append(files, file{p, st.ModTime()})
		}
	}
	slices.SortStableFunc(files, func(a, b file) int { return a.mod.Compare(b.mod) })
	var b strings.Builder
	for _, f := range files {
		data, err := os.ReadFile(f.path) // #nosec G304 -- a file in the service log directory
		if err != nil {
			return "", err
		}
		b.WriteString("=== " + filepath.Base(f.path) + " ===\n")
		b.Write(data)
		if len(data) > 0 && data[len(data)-1] != '\n' {
			b.WriteByte('\n')
		}
	}
	s := b.String()
	if len(s) > max {
		s = s[len(s)-max:]
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			s = s[i+1:]
		}
	}
	return Redact(s), nil
}
