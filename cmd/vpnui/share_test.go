package main

import (
	"strings"
	"testing"
	"time"

	"splitway/internal/ipc"
	"splitway/internal/store"
	"splitway/internal/subscription"
)

func TestShareScope(t *testing.T) {
	v := &VPN{}
	for _, tc := range []struct{ scope, profile string }{
		{"profile", ""}, {"profile", " "}, {"subscription", store.NewID()}, {"", ""}, {"unknown", store.NewID()},
	} {
		got := v.prepareShare(ipc.ShareTarget{SubscriptionID: store.NewID(), ProfileID: tc.profile}, "copy", tc.scope, time.Now(), func(string, any, any) error { t.Fatal("scope mismatch reached the service"); return nil })
		if got.Status != "failed" || got.ID != "" || v.pendingShare.id != "" {
			t.Fatal("scope mismatch created an approval")
		}
	}
}

func TestShareConsent(t *testing.T) {
	target := ipc.ShareTarget{SubscriptionID: store.NewID(), ProfileID: store.NewID()}
	rev := strings.Repeat("a", 64)
	now := time.Now()
	for _, tc := range []struct {
		name     string
		want     string
		launches int
	}{
		{"accept", "copied", 1}, {"cancel", "changed", 0}, {"expired", "changed", 0}, {"replaced", "changed", 0}, {"unknown", "changed", 0}, {"wrong-result", "failed", 1}, {"uac-cancel", "canceled", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := &VPN{}
			called := 0
			describe := func(method string, p, out any) error {
				if method != "share.describe" || p != target {
					t.Fatal("preparation requested export or changed the target")
				}
				*out.(*subscription.ShareInfo) = subscription.ShareInfo{Name: "A\nB\u202eC", Revision: rev}
				return nil
			}
			review := v.prepareShare(target, "copy", "profile", now, describe)
			if review.Status != "ready" || review.Scope != "profile" || review.Name != "A B C" || review.ID == "" {
				t.Fatal("missing or unsafe warning")
			}
			when := now
			switch tc.name {
			case "cancel":
				v.CancelShare(review.ID)
			case "expired":
				when = now.Add(10 * time.Minute)
			case "replaced":
				v.prepareShare(target, "qr", "profile", now, describe)
			case "unknown":
				review.ID = store.NewID()
			}
			launch := func(a shareApproval) int {
				called++
				if a.ShareTarget != target || a.Revision != rev || a.Action != "copy" {
					t.Fatal("approval changed")
				}
				if tc.name == "wrong-result" {
					return shareShown
				}
				if tc.name == "uac-cancel" {
					return shareCanceled
				}
				return shareCopied
			}
			if got := v.confirmShare(review.ID, when, launch, func() uint32 { return 8 }); got != tc.want || called != tc.launches {
				t.Fatalf("status %q, launches %d", got, called)
			}
			if (v.sharedSeq == 8) != (tc.want == "copied") {
				t.Fatal("wrong clipboard sequence")
			}
			if v.confirmShare(review.ID, when, launch, func() uint32 { return 9 }) != "changed" || called != tc.launches {
				t.Fatal("replayed consent")
			}
		})
	}
}

func TestShareQRReview(t *testing.T) {
	v := &VPN{}
	target := ipc.ShareTarget{SubscriptionID: store.NewID()}
	describe := func(method string, p, out any) error {
		*out.(*subscription.ShareInfo) = subscription.ShareInfo{Name: "Example", Revision: strings.Repeat("a", 64)}
		return nil
	}
	for _, action := range []string{"", "--share-copy", "unknown"} {
		if v.prepareShare(target, action, "subscription", time.Now(), describe).Status == "ready" {
			t.Fatal("unexpected action")
		}
	}
	review := v.prepareShare(target, "qr", "subscription", time.Now(), describe)
	v.CancelShare("other")
	got := v.confirmShare(review.ID, time.Now(), func(a shareApproval) int {
		if a.Action != "qr" || a.ShareTarget != target {
			t.Fatal("wrong QR")
		}
		return shareShown
	}, func() uint32 { t.Fatal("touched clipboard"); return 0 })
	if got != "shown" {
		t.Fatal("QR was not shown")
	}
}

func TestShareApprovedExport(t *testing.T) {
	target := ipc.ShareTarget{SubscriptionID: store.NewID()}
	rev := strings.Repeat("a", 64)
	for _, tc := range []struct {
		name string
		want int
	}{
		{"denied", shareDenied}, {"edited", shareChanged}, {"stale", shareChanged}, {"busy", shareWriteFailed}, {"accepted", shareCopied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls, writes := 0, 0
			result := shareWithConsent(ipc.ShareExportParams{ShareTarget: target, Revision: rev}, func(method string, p, out any) error {
				calls++
				if method == "share.preview" {
					if tc.name == "denied" {
						return ipc.Errorf(ipc.CodeInsufficientRights, "denied")
					}
					*out.(*subscription.ShareInfo) = subscription.ShareInfo{Name: "Lab", Revision: rev}
					if tc.name == "edited" {
						out.(*subscription.ShareInfo).Revision = strings.Repeat("b", 64)
					}
					return nil
				}
				req := p.(ipc.ShareExportParams)
				if req.ShareTarget != target || req.Revision != rev || method != "share.export" {
					t.Fatal("different object")
				}
				if tc.name == "stale" {
					return ipc.Errorf(ipc.CodeNotFound, "stale")
				}
				out.(*ipc.ShareResult).URI = "https://example.test/secret"
				return nil
			}, func(name, uri string) int {
				writes++
				if name != "Lab" || uri != "https://example.test/secret" {
					t.Fatal("wrong link")
				}
				if tc.name == "busy" {
					return shareWriteFailed
				}
				return shareCopied
			})
			if result != tc.want || (calls == 2) != (tc.name != "edited" && tc.name != "denied") || (writes == 1) != (tc.name == "accepted" || tc.name == "busy") {
				t.Fatal("incorrect status or side effect")
			}
		})
	}
}
