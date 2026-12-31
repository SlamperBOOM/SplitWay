package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBackupPreservesExisting(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "old")
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if verifiedWrite(path, []byte("bad"), "wrong-password", "") == nil {
		t.Fatal("unverified write")
	}
	if verifiedWrite(path, []byte("new"), "", "other") == nil {
		t.Fatal("overwrote changed file")
	}
	files, _ := os.ReadDir(dir)
	b, _ := os.ReadFile(path)
	if len(files) != 1 || string(b) != "original" {
		t.Fatal("previous copy or cleanup")
	}
}
