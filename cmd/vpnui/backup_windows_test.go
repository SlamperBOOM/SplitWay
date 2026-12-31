package main

import (
	"bytes"
	"os"
	"path/filepath"
	"splitway/internal/backup"
	"splitway/internal/ipc"
	"splitway/internal/store"
	"testing"
	"time"
)

func TestAutomaticArchive(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AppData", dir)
	if path, err := jobPath(); err != nil || filepath.Dir(filepath.Dir(path)) != dir {
		t.Fatal("not isolated")
	}
	path := filepath.Join(dir, "archive")
	old := []byte("previous")
	if err := os.WriteFile(path, old, 0600); err != nil {
		t.Fatal(err)
	}
	pw := store.NewID()
	j := backupJob{Path: path, Revision: "a", File: fileDigest(old), Request: ipc.BackupRequest{Token: store.NewID(), Password: pw, Auto: true}}
	if err := j.persist(); err != nil {
		t.Fatal(err)
	}
	job, _ := jobPath()
	raw, err := os.ReadFile(job)
	if err != nil || bytes.Contains(raw, []byte(pw)) {
		t.Fatal("unprotected job")
	}
	now := time.Now()
	v := &VPN{}
	revision := "a"
	writes := 0
	call := func(_ string, in, out any) error {
		req := in.(ipc.BackupRequest)
		if req.Password != pw || req.Token != j.Request.Token {
			t.Fatal("lost job")
		}
		data := out.(*ipc.BackupData)
		data.Digest = revision
		if !req.Probe {
			writes++
			b, e := backup.Seal([]byte(revision), pw)
			if e != nil {
				return e
			}
			data.Content = string(b)
		}
		return nil
	}
	tick := func(seconds int) { v.checkBackup(now.Add(time.Duration(seconds)*time.Second), call) }
	tick(0)
	tick(70)
	if writes != 0 || !v.BackupStatus().Enabled {
		t.Fatal("unchanged job")
	}
	revision = "b"
	tick(80)
	revision = "c"
	tick(110)
	tick(169)
	if writes != 0 {
		t.Fatal("early update")
	}
	tick(170)
	tick(250)
	b, err := readArchive(path)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := backup.Open(b, pw)
	if err != nil || string(plain) != "c" || writes != 1 {
		t.Fatal("archive update")
	}
	v = &VPN{}
	tick(300)
	tick(380)
	if writes != 1 {
		t.Fatal("restart rewrote file")
	}
	revision = "d"
	tick(390)
	if err = os.Rename(path, path+".moved"); err != nil {
		t.Fatal(err)
	}
	tick(460)
	if v.BackupStatus().Problem == "" {
		t.Fatal("missing destination not reported")
	}
	if err = os.Rename(path+".moved", path); err != nil {
		t.Fatal(err)
	}
	after, _ := readArchive(path)
	if !bytes.Equal(b, after) {
		t.Fatal("previous archive lost")
	}
	v.backups.set(backupJob{})
	tick(530)
	tick(610)
	if writes != 2 {
		t.Fatal("disabled job wrote a file")
	}
}
