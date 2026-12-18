package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	qr "github.com/piglig/go-qr"

	"splitway/internal/ipc"
	"splitway/internal/profile"
	"splitway/internal/store"
	"splitway/internal/subscription"
)

func TestQRExactURI(t *testing.T) {
	for _, uri := range []string{"https://example.test/x%2Fy?k=a%2Bb&k=%23#fragment", "trojan://p%23x@one.example:443?security=tls#Profile"} {
		img, err := shareImage(uri, 480)
		if err != nil {
			t.Fatal("failed to generate test code")
		}
		got, err := qr.Decode(img)
		clear(img.Pix)
		if err != nil || got != uri {
			t.Fatal("decoded URI differs from the original")
		}
		if strings.HasPrefix(uri, "trojan:") {
			p, err := profile.Parse(got, "")
			if err != nil || p.Name != "Profile" || p.Secrets[profile.SecretPassword] != "p#x" {
				t.Fatal("QR did not reimport")
			}
		}
	}
}

// Render the exported URI with room for a version 40 QR at two pixels per module.
// The recipient must be able to import the decoded image as one standalone node.
func TestQRMemberRoundTrip(t *testing.T) {
	dir := filepath.Join("..", "..", "tests", "testdata", "sharelinks", "valid")
	files, err := filepath.Glob(filepath.Join(dir, "*.txt"))
	if err != nil || len(files) == 0 {
		t.Fatal("missing share link fixtures")
	}
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			want, err := profile.Parse(strings.TrimSpace(string(data)), "")
			if err != nil {
				t.Fatal("invalid fixture")
			}
			settings, err := json.Marshal(want.Settings)
			if err != nil {
				t.Fatal(err)
			}
			node := profile.Profile{Name: want.Name, Protocol: want.Protocol, Settings: settings,
				SubscriptionID: "local-sub", PolicyID: "local-policy", SecretRef: "local-ref"}
			uri, err := profile.ExportShareLink(node, want.Secrets)
			if err != nil || strings.Contains(uri, "local-") {
				t.Fatal("invalid export")
			}
			img, err := shareImage(uri, 370)
			if err != nil {
				t.Fatal("QR generation failed")
			}
			decoded, err := qr.Decode(img)
			clear(img.Pix)
			if err != nil || decoded != uri {
				t.Fatal("changed URI")
			}
			got, err := profile.Parse(decoded, "")
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatal("changed profile after QR import")
			}
		})
	}
}

func TestQRSize(t *testing.T) {
	// Version 40-M in byte mode, with a four-module border and two pixels per module.
	const prefix = "https://example.test/?q="
	uri := prefix + strings.Repeat("x", 2331-len(prefix))
	img, err := shareImage(uri, 370)
	if err != nil {
		t.Fatal("maximum payload rejected")
	}
	got, err := qr.Decode(img)
	clear(img.Pix)
	if err != nil || got != uri {
		t.Fatal("maximum payload did not round-trip")
	}

	for _, tc := range []struct {
		name string
		uri  string
		side int
	}{
		{"one extra byte", uri + "x", 560},
		{"one pixel short", uri, 369},
		{"small screen", "https://example.test", 15},
		{"empty", "", 640},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if img, err := shareImage(tc.uri, tc.side); img != nil || !errors.Is(err, errQRSize) {
				t.Fatal("expected a size error without a partial image")
			}
		})
	}
}

func TestQRDenied(t *testing.T) {
	target := ipc.ShareTarget{SubscriptionID: store.NewID()}
	result := shareWithConsent(ipc.ShareExportParams{ShareTarget: target, Revision: strings.Repeat("a", 64)}, func(method string, p, out any) error {
		if method == "share.preview" {
			*out.(*subscription.ShareInfo) = subscription.ShareInfo{Name: "Lab", Revision: strings.Repeat("a", 64)}
			return nil
		}
		return ipc.Errorf(ipc.CodeInsufficientRights, "denied")
	}, func(string, string) int { t.Fatal("displayed QR after denial"); return shareFailed })
	if result != shareDenied {
		t.Fatal("expected denial")
	}
}
