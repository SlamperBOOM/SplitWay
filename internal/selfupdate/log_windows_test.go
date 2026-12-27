package selfupdate

import (
	"errors"
	"net/url"
	"os"
	"strings"
	"testing"
)

func TestUpdateExport(t *testing.T) {
	old := logDir
	t.Cleanup(func() { logDir = old })
	logDir = t.TempDir()
	const service = "=== vpnsvc.log ===\nservice\n"
	if AppendLog(service) != service {
		t.Fatal("empty log changed export")
	}
	Trace("asset response", "http_status", 403)
	Failure("installer", &url.Error{Op: "Get", URL: "https://cdn.invalid/?sig=private", Err: errors.New("secret body")})
	Failure("cache", &os.PathError{Op: "open", Path: "private-folder", Err: os.ErrPermission})
	got := AppendLog(service)
	for _, want := range []string{service, "=== update.log ===", `"http_status":403`, "installer", "permission"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %s", want, got)
		}
	}
	for _, bad := range []string{"private", "cdn.invalid", "secret body"} {
		if strings.Contains(got, bad) {
			t.Fatal("sensitive details in export")
		}
	}
}
