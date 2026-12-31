package ipc

import (
	"context"
	"splitway/internal/store"
	"testing"
	"time"
)

func TestBackupConsent(t *testing.T) {
	a := backupAccess{db: store.New(t.TempDir()), pending: map[BackupGrant]time.Time{}}
	who := Identity{SID: "user", InstalledUI: true}
	ctx := context.WithValue(context.Background(), callerKey{}, func() Identity { return who })
	req := BackupRequest{Token: store.NewID(), Password: "synthetic123"}
	grant := req.Grant(who.SID)
	if _, err := a.issue(ctx, grant); err == nil {
		t.Fatal("unprivileged approval")
	}
	who.Administrator = true
	if _, err := a.issue(ctx, grant); err != nil {
		t.Fatal(err)
	}
	who.Administrator = false
	for _, change := range []func(*BackupRequest){func(p *BackupRequest) { p.Auto = true }, func(p *BackupRequest) { p.Profile = store.NewID() }, func(p *BackupRequest) { p.Password += "x" }} {
		bad := req
		change(&bad)
		if a.authorize(ctx, bad, false) == nil {
			t.Fatal("rebound grant")
		}
	}
	who.SID = "other"
	if a.authorize(ctx, req, false) == nil {
		t.Fatal("different user")
	}
	who.SID = "user"
	if a.authorize(ctx, req, false) != nil || a.authorize(ctx, req, false) == nil {
		t.Fatal("single use")
	}
	req.Auto = true
	grant = req.Grant(who.SID)
	a.pending[grant] = time.Now().Add(time.Minute)
	if a.authorize(ctx, req, true) != nil || a.authorize(ctx, req, false) != nil {
		t.Fatal("activation")
	}
	if err := a.db.Delete(grantName(who.SID)); err != nil {
		t.Fatal(err)
	}
	if a.authorize(ctx, req, false) == nil {
		t.Fatal("revocation")
	}
}
