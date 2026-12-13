package subscription

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestFetch(t *testing.T) {
	var ua string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ua = r.UserAgent()
		switch r.URL.Path {
		case "/ok":
			w.Header().Set("Profile-Title", "Lab")
			_, _ = w.Write([]byte(plain))
		case "/big":
			_, _ = w.Write([]byte(strings.Repeat("a", MaxBody+1)))
		case "/to-http":
			http.Redirect(w, r, "http://sub.example.com/x", http.StatusFound)
		default:
			http.Error(w, "nope", http.StatusForbidden)
		}
	}))
	defer srv.Close()

	body, h, err := Fetch(context.Background(), srv.Client(), srv.URL+"/ok", "0.7.0")
	if err != nil || string(body) != plain || h.Get("Profile-Title") != "Lab" {
		t.Fatalf("Fetch: %v %q", err, h)
	}
	if ua != "Splitway/0.7.0" {
		t.Errorf("User-Agent %q", ua)
	}
	for path, want := range map[string]string{
		"/denied":  "HTTP 403",
		"/big":     "exceeds 1 MiB",
		"/to-http": "only https://",
	} {
		_, _, err := Fetch(context.Background(), srv.Client(), srv.URL+path+"?token=secret-token", "0.7.0")
		var fe *FetchError
		if !errors.As(err, &fe) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want a FetchError with %q", path, err, want)
		}
		if err != nil && strings.Contains(err.Error(), "secret-token") {
			t.Errorf("%s: the error shows the URL: %v", path, err)
		}
	}
	if _, _, err := Fetch(context.Background(), srv.Client(), strings.Replace(srv.URL, "https", "http", 1)+"/ok", "0.7.0"); err == nil {
		t.Error("fetched over plain http")
	}
}

func TestFetchTimeout(t *testing.T) {
	if Timeout != 15*time.Second {
		t.Errorf("Timeout %s, want 15 s", Timeout)
	}
	done := make(chan struct{})
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-done:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(done)
	old := Timeout
	Timeout = 200 * time.Millisecond
	defer func() { Timeout = old }()
	start := time.Now()
	_, _, err := Fetch(context.Background(), srv.Client(), srv.URL+"/slow?token=secret-token", "0.7.0")
	var fe *FetchError
	if !errors.As(err, &fe) || time.Since(start) > 5*time.Second || strings.Contains(err.Error(), "secret-token") {
		t.Fatalf("slow server: %v after %s", err, time.Since(start))
	}
}

func TestFetchRedirectPrivacy(t *testing.T) {
	dst := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, present := r.Header["Referer"]; present {
			t.Error("redirect forwarded Referer")
		}
		if r.URL.Path == "/first" {
			http.Redirect(w, r, "/second", http.StatusTemporaryRedirect)
			return
		}
		_, _ = w.Write([]byte(plain))
	}))
	defer dst.Close()
	src := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/loop" {
			http.Redirect(w, r, "/loop", http.StatusFound)
			return
		}
		http.Redirect(w, r, dst.URL+"/first", http.StatusFound)
	}))
	defer src.Close()
	body, _, err := Fetch(t.Context(), src.Client(), src.URL+"/private?token=fake", "test")
	if err != nil || string(body) != plain {
		t.Fatalf("HTTPS redirects failed: %v", err)
	}
	if _, _, err := Fetch(t.Context(), src.Client(), src.URL+"/loop", "test"); err == nil {
		t.Fatal("redirect loop accepted")
	}
}
