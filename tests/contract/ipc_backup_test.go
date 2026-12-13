package contract

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"splitway/internal/backup"
	"splitway/internal/ipc"
	"splitway/internal/policy"
	"splitway/internal/profile"
	"splitway/internal/store"
)

// backupClient serves profile.* and backup.* over a fresh store; disconnects counts the
// session.disconnect calls a replace makes.
func backupClient(t *testing.T) (*ipc.Client, *int) {
	t.Helper()
	return backupClientAs(t, ipc.Identity{SID: "S-1-5-21-1-1-1-1001", Administrator: true}, nil)
}

func backupClientAs(t *testing.T, who ipc.Identity, failure error) (*ipc.Client, *int) {
	t.Helper()
	dir := t.TempDir()
	st := store.New(dir)
	pol := &policy.Repo{Store: st}
	sec := &store.Secrets{Dir: filepath.Join(dir, "secrets"), P: xorProtector{}}
	repos := backup.Repos{
		Profiles: &profile.Repo{Store: st, Secrets: sec},
		Policies: pol, Secrets: sec, Settings: &store.SettingsRepo{Store: st},
	}
	disconnects := 0
	r := ipc.NewRouter()
	ipc.RegisterProfile(r, repos.Profiles, func() {})
	ipc.RegisterBackup(r, repos, "0.3.0-test", func() error { disconnects++; return nil })
	srv := ipc.NewServer(r)
	srv.Identify = func(net.Conn) (ipc.Identity, error) { return who, failure }
	name := fmt.Sprintf(`\\.\pipe\Splitway-backup-%d`, time.Now().UnixNano())
	l, err := ipc.Listen(name)
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(t.Context(), l) //nolint:errcheck
	c, err := ipc.Dial(t.Context(), name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c, &disconnects
}

func TestIPCBackupRoundTrip(t *testing.T) {
	src, _ := backupClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	content := sample(t, "valid/awg31-amnezia.conf")
	if err := src.Call(ctx, "profile.import", map[string]string{"content": content, "sourceName": "Home.conf"}, nil); err != nil {
		t.Fatal(err)
	}
	wantCode(t, src.Call(ctx, "backup.export", map[string]string{"password": "short"}, nil), ipc.CodeBadRequest)
	var exp struct {
		Content string `json:"content"`
	}
	if err := src.Call(ctx, "backup.export", map[string]string{"password": "correct horse battery"}, &exp); err != nil {
		t.Fatal(err)
	}
	for _, l := range strings.Split(content, "\n") {
		if k, v, ok := strings.Cut(l, " = "); ok && k == "PrivateKey" && strings.Contains(exp.Content, v) {
			t.Fatal("private key readable in the backup file")
		}
	}

	dst, disconnects := backupClient(t)
	wantCode(t, dst.Call(ctx, "backup.import", map[string]string{"content": exp.Content, "password": "wrong password!", "mode": "merge"}, nil), "BACKUP_PASSWORD")
	damaged := strings.Replace(exp.Content, `"version":2`, `"version":0`, 1)
	wantCode(t, dst.Call(ctx, "backup.import", map[string]string{"content": damaged, "password": "correct horse battery", "mode": "merge"}, nil), "BACKUP_DAMAGED")
	wantCode(t, dst.Call(ctx, "backup.import", map[string]string{"content": exp.Content, "password": "correct horse battery", "mode": "overwrite"}, nil), ipc.CodeBadRequest)
	var list []profile.Profile
	if err := dst.Call(ctx, "profile.list", nil, &list); err != nil || len(list) != 0 {
		t.Fatalf("a failed import stored %d profiles", len(list))
	}

	var counts backup.Counts
	if err := dst.Call(ctx, "backup.import", map[string]string{"content": exp.Content, "password": "correct horse battery", "mode": "merge"}, &counts); err != nil {
		t.Fatal(err)
	}
	if counts.Profiles != 1 || counts.Policies != 0 || counts.Lists != 0 || *disconnects != 0 {
		t.Fatalf("merge counts %+v, disconnects %d", counts, *disconnects)
	}
	if err := dst.Call(ctx, "backup.import", map[string]string{"content": exp.Content, "password": "correct horse battery", "mode": "replace"}, &counts); err != nil {
		t.Fatal(err)
	}
	if *disconnects != 1 {
		t.Fatalf("replace did not disconnect first: %d", *disconnects)
	}
	if err := dst.Call(ctx, "profile.list", nil, &list); err != nil || len(list) != 1 || list[0].Name != "Home" {
		t.Fatalf("after replace: %+v %v", list, err)
	}

	big := strings.Repeat("A", 6<<20+1)
	wantCode(t, dst.Call(ctx, "backup.import", map[string]string{"content": big, "password": "correct horse battery", "mode": "merge"}, nil), "BACKUP_TOO_LARGE")
}

// 004 FR-011: a backup of the format before feature 004 is refused with a clear message.
func TestIPCBackupOlderFormat(t *testing.T) {
	c, _ := backupClient(t)
	old, err := os.ReadFile(filepath.Join("..", "..", "internal", "backup", "testdata", "golden-v1.cvpnbackup"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	err = c.Call(ctx, "backup.import", map[string]string{"content": string(old), "password": "correct horse battery", "mode": "merge"}, nil)
	wantCode(t, err, ipc.CodeBadRequest)
	if err == nil || !strings.Contains(err.Error(), "This backup is from an older version of Splitway and cannot be restored.") {
		t.Fatalf("got %v", err)
	}
}

func TestIPCBackupRequiresVerifiedAdministrator(t *testing.T) {
	for _, tc := range []struct {
		name    string
		who     ipc.Identity
		failure error
	}{
		{"user A", ipc.Identity{SID: "S-1-5-21-1-1-1-1002"}, nil},
		{"user B", ipc.Identity{SID: "S-1-5-21-1-1-1-1003"}, nil},
		{"anonymous", ipc.Identity{Administrator: true}, nil},
		{"identity failure", ipc.Identity{SID: "S-1-5-21-1-1-1-1001", Administrator: true}, os.ErrPermission},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := backupClientAs(t, tc.who, tc.failure)
			var exp ipc.BackupExportResult
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			err := c.Call(ctx, "backup.export", ipc.BackupExportParams{Password: "correct horse battery"}, &exp)
			wantCode(t, err, ipc.CodeInsufficientRights)
			if exp.Content != "" {
				t.Fatal("denied export returned an archive")
			}
			err = c.Call(ctx, "backup.export", map[string]any{"password": "correct horse battery", "administrator": true}, &exp)
			wantCode(t, err, ipc.CodeBadRequest)
		})
	}
}
