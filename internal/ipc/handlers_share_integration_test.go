package ipc

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"splitway/internal/profile"
	"splitway/internal/store"
	"splitway/internal/subscription"
)

type shareProtector struct{}

func (shareProtector) Protect(b []byte) ([]byte, error)   { return slices.Clone(b), nil }
func (shareProtector) Unprotect(b []byte) ([]byte, error) { return slices.Clone(b), nil }

func shareFixture(t *testing.T) (*Router, *subscription.Service, subscription.Subscription) {
	t.Helper()
	dir := t.TempDir()
	st := store.New(dir)
	secrets := &store.Secrets{Dir: filepath.Join(dir, "secrets"), P: shareProtector{}}
	svc := &subscription.Service{Store: st, Secrets: secrets, Profiles: &profile.Repo{Store: st, Secrets: secrets},
		Fetch: func(context.Context, string) ([]byte, http.Header, error) {
			return []byte("trojan://first@one.example:443#One\ntrojan://other@two.example:443#Two"), nil, nil
		}}
	r := NewRouter()
	RegisterShare(r, svc.Share)
	events := 0
	RegisterSubscription(r, svc, func(event string, data any) {
		events++
		b, _ := json.Marshal(data)
		if events != 1 || event != "subscription.updated" || strings.Contains(string(b), "private") {
			t.Fatal("unexpected event or secret in event")
		}
	})
	resp := requestShare(t, r, Identity{}, "subscription.add", SubscriptionAddParams{URL: "https://sub.example/token?key=private"})
	if resp.Error != nil || events != 1 {
		t.Fatal("setup failed")
	}
	return r, svc, resp.Result.(SubscriptionResult).Subscription
}

func TestShareURLIsolation(t *testing.T) {
	r, _, s := shareFixture(t)
	who := Identity{SID: "S-1-5-21-1", Administrator: true, InstalledUI: true}
	target := ShareTarget{SubscriptionID: s.ID}
	preview := requestShare(t, r, who, "share.preview", target)
	if preview.Error != nil {
		t.Fatal("preview failed")
	}
	rev := preview.Result.(subscription.ShareInfo).Revision
	resp := requestShare(t, r, who, "share.export", ShareExportParams{target, rev})
	if resp.Error != nil || resp.Result.(ShareResult).URI != "https://sub.example/token?key=private" {
		t.Fatal("bad export")
	}
	for _, result := range []Response{preview, requestShare(t, r, Identity{}, "subscription.list", Empty{}), requestShare(t, r, Identity{}, "share.export", ShareExportParams{target, rev})} {
		b, _ := json.Marshal(result)
		if strings.Contains(string(b), "private") {
			t.Fatal("URL outside export")
		}
	}
}

func TestShareMember(t *testing.T) {
	for _, tc := range []string{"active", "detached", "foreign", "substituted", "renamed", "pending TLS", "pending removal"} {
		t.Run(tc, func(t *testing.T) {
			r, svc, s := shareFixture(t)
			who := Identity{SID: "S-1-5-21-1", Administrator: true, InstalledUI: true}
			target := ShareTarget{SubscriptionID: s.ID, ProfileID: s.ProfileIDs[0]}
			preview := requestShare(t, r, who, "share.preview", target)
			if preview.Error != nil || preview.Result.(subscription.ShareInfo).Name != "One" {
				t.Fatal("missing member preview")
			}
			rev := preview.Result.(subscription.ShareInfo).Revision
			switch tc {
			case "detached":
				if err := svc.Profiles.DetachSubscription(s.ID); err != nil {
					t.Fatal(err)
				}
			case "foreign":
				other, err := svc.Add(t.Context(), "https://other.example/sub")
				if err != nil {
					t.Fatal(err)
				}
				target.SubscriptionID = other.ID
			case "substituted":
				target.ProfileID = s.ProfileIDs[1]
			case "renamed":
				name := "Changed"
				if _, err := svc.Profiles.Update(target.ProfileID, profile.Update{Name: &name}); err != nil {
					t.Fatal(err)
				}
			case "pending TLS", "pending removal":
				svc.Connected = func() string { return target.ProfileID }
				svc.Fetch = func(context.Context, string) ([]byte, http.Header, error) {
					body := "trojan://other@two.example:443#Two"
					if tc == "pending TLS" {
						body += "\ntrojan://first@one.example:443?allowInsecure=1#One"
					}
					return []byte(body), nil, nil
				}
				_, err := svc.Refresh(t.Context(), s.ID)
				if (err != nil) != (tc == "pending TLS") {
					t.Fatal("failed to prepare pending state")
				}
			}
			if tc == "detached" || tc == "foreign" || strings.HasPrefix(tc, "pending") {
				if requestShare(t, r, who, "share.preview", target).Error == nil {
					t.Fatal("preview accepted ineligible profile")
				}
			}
			resp := requestShare(t, r, who, "share.export", ShareExportParams{target, rev})
			if tc != "active" {
				if resp.Error == nil || resp.Result != nil {
					t.Fatal("released wrong configuration")
				}
				return
			}
			if resp.Error != nil {
				t.Fatal("could not export member")
			}
			link := resp.Result.(ShareResult).URI
			parsed, err := profile.Parse(link, "")
			if err != nil || parsed.Name != "One" || parsed.Secrets[profile.SecretPassword] != "first" || strings.Contains(link, "private") || strings.Contains(link, "other") || strings.Contains(link, "two.example") {
				t.Fatal("wrong member or extra secrets")
			}
		})
	}
}
