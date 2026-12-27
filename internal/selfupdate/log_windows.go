package selfupdate

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"

	"splitway/internal/logging"
)

// Set once at startup. Tests and other consumers do not touch the user's logs.
var logDir string
var logMu sync.Mutex

func EnableLog() {
	if base, err := os.UserCacheDir(); err == nil {
		logDir = filepath.Join(base, "Splitway", "update-logs")
	}
}

// Open per event so the helper can rotate the file after the UI exits.
// Callers pass only fixed labels, validated versions and numbers.
func Trace(event string, attrs ...any) {
	if logDir == "" {
		return
	}
	logMu.Lock()
	defer logMu.Unlock()
	f, err := logging.OpenRotating(logDir, "update.log", 128<<10, 1)
	if err != nil {
		return
	}
	defer f.Close()
	logging.New(f, "info").Info(event, attrs...)
}

func AppendLog(service string) string {
	if logDir == "" {
		return service
	}
	logMu.Lock()
	defer logMu.Unlock()
	data, err := logging.Export(logDir, 300<<10)
	if err != nil || data == "" {
		return service
	}
	return service + "\n" + data
}

// Never stringify transport or filesystem errors. They may contain signed URLs or paths.
func Failure(stage string, err error) string {
	reason := "unknown"
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	var network net.Error
	var errno syscall.Errno
	switch {
	case errors.Is(err, ErrSignature):
		reason = "signature"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		reason = "incomplete"
	case errors.Is(err, context.Canceled):
		reason = "cancelled"
	case errors.As(err, &dns):
		reason = "dns"
	case errors.As(err, &cert):
		reason = "tls"
	case errors.As(err, &network) && network.Timeout():
		reason = "timeout"
	case errors.Is(err, os.ErrPermission):
		reason = "permission"
	case errors.Is(err, os.ErrNotExist):
		reason = "missing"
	case errors.As(err, &network):
		reason = "network"
	}
	errors.As(err, &errno)
	Trace("failed", "stage", stage, "reason", reason, "os_code", int(errno))
	return reason
}
