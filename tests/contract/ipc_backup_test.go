package contract

import (
	"context"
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
	return serve(t, r), &disconnects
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
