package logging

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
)

// sensitiveKeys are attribute keys whose values are always replaced (compared lowercase,
// with '_' and '-' removed).
var sensitiveKeys = map[string]bool{
	"privatekey": true, "presharedkey": true, "psk": true, "key": true,
	"password": true, "pass": true, "passwd": true, "token": true, "secret": true,
	"uuid": true, "content": true, "authuserpass": true,
}

var (
	pemBlock  = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]+-----.*?-----END [A-Z0-9 ]+-----`)
	shareLink = regexp.MustCompile(`(?i)\b(vless|vmess|trojan|ss|ssr|hysteria2?|hy2|tuic)://\S+`)
	// WireGuard/AmneziaWG keys: 32 bytes base64 = 43 chars + '='.
	wgKeyRe = regexp.MustCompile(`[A-Za-z0-9+/]{42}[AEIMQUYcgkosw048]=`)
	// key=value / key: value pairs naming a secret.
	secretPair = regexp.MustCompile(`(?i)\b(private[_-]?key|preshared[_-]?key|password|passwd|token|secret)(\s*[=:]\s*)\S+`)
)

const redacted = "[REDACTED]"

// Redact removes secret-shaped substrings from s. Used for log lines and logs.export.
func Redact(s string) string {
	s = pemBlock.ReplaceAllString(s, redacted)
	s = shareLink.ReplaceAllString(s, "$1://"+redacted)
	s = secretPair.ReplaceAllString(s, "$1$2"+redacted)
	return wgKeyRe.ReplaceAllString(s, redacted)
}

// New returns a JSON logger writing to w that redacts secrets and replaces lists with
// their size. level is "debug", "info", "warn", or "error" (default info).
func New(w io.Writer, level string) *slog.Logger {
	var lv slog.Level
	if err := lv.UnmarshalText([]byte(level)); err != nil {
		lv = slog.LevelInfo
	}
	return slog.New(redactingHandler{slog.NewJSONHandler(w, &slog.HandlerOptions{
		Level:       lv,
		ReplaceAttr: replaceAttr,
	})})
}

func replaceAttr(_ []string, a slog.Attr) slog.Attr {
	k := strings.NewReplacer("_", "", "-", "").Replace(strings.ToLower(a.Key))
	if sensitiveKeys[k] {
		return slog.String(a.Key, redacted)
	}
	v := a.Value.Resolve()
	switch v.Kind() {
	case slog.KindString:
		return slog.String(a.Key, Redact(v.String()))
	case slog.KindAny:
		val := v.Any()
		if err, ok := val.(error); ok {
			return slog.String(a.Key, Redact(err.Error()))
		}
		// Never log full rule or destination lists (Constitution VI): only their size.
		if rv := reflect.ValueOf(val); rv.Kind() == reflect.Slice || rv.Kind() == reflect.Array || rv.Kind() == reflect.Map {
			return slog.String(a.Key, fmt.Sprintf("%d items", rv.Len()))
		}
		return slog.String(a.Key, Redact(fmt.Sprint(val)))
	}
	return a
}

// redactingHandler also scrubs the message text, which ReplaceAttr does not see.
type redactingHandler struct{ slog.Handler }

func (h redactingHandler) Handle(ctx context.Context, r slog.Record) error {
	r2 := slog.NewRecord(r.Time, r.Level, Redact(r.Message), r.PC)
	r.Attrs(func(a slog.Attr) bool { r2.AddAttrs(a); return true })
	return h.Handler.Handle(ctx, r2)
}

func (h redactingHandler) WithAttrs(as []slog.Attr) slog.Handler {
	return redactingHandler{h.Handler.WithAttrs(as)}
}

func (h redactingHandler) WithGroup(name string) slog.Handler {
	return redactingHandler{h.Handler.WithGroup(name)}
}

// DefaultDir is %ProgramData%\CustomVPNClient\logs.
func DefaultDir() string {
	return filepath.Join(os.Getenv("ProgramData"), "CustomVPNClient", "logs")
}

// RotatingFile is a size-rotated log file keeping `keep` numbered backups.
type RotatingFile struct {
	mu      sync.Mutex
	path    string
	maxSize int64
	keep    int
	f       *os.File
	size    int64
}

// OpenRotating opens dir/name for appending.
func OpenRotating(dir, name string, maxSize int64, keep int) (*RotatingFile, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	r := &RotatingFile{path: filepath.Join(dir, name), maxSize: maxSize, keep: keep}
	return r, r.open()
}

func (r *RotatingFile) open() error {
	f, err := os.OpenFile(r.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return err
	}
	r.f, r.size = f, st.Size()
	return nil
}

func (r *RotatingFile) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.size > 0 && r.size+int64(len(p)) > r.maxSize {
		if err := r.rotate(); err != nil {
			return 0, err
		}
	}
	n, err := r.f.Write(p)
	r.size += int64(n)
	return n, err
}

func (r *RotatingFile) rotate() error {
	if err := r.f.Close(); err != nil {
		return err
	}
	_ = os.Remove(fmt.Sprintf("%s.%d", r.path, r.keep))
	for i := r.keep - 1; i >= 1; i-- {
		_ = os.Rename(fmt.Sprintf("%s.%d", r.path, i), fmt.Sprintf("%s.%d", r.path, i+1))
	}
	if err := os.Rename(r.path, r.path+".1"); err != nil {
		return err
	}
	return r.open()
}

// Close closes the current file.
func (r *RotatingFile) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.f.Close()
}
