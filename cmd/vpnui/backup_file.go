package main

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"splitway/internal/backup"
	"splitway/internal/ipc"
)

func readArchive(path string) ([]byte, error) {
	f, err := os.Open(path) // #nosec G304 -- UI process reads only the native selection, its temporary file or its local job.
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, ipc.MaxBackupSize+1))
	if len(b) > ipc.MaxBackupSize {
		return nil, errors.New("BACKUP_TOO_LARGE")
	}
	return b, err
}
func fileDigest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func verifiedWrite(path string, data []byte, password, expected string) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".splitway-*")
	if err != nil {
		return errors.New("BACKUP_WRITE")
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }()
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		return errors.New("BACKUP_WRITE")
	}
	check, err := readArchive(tmp)
	if err != nil || !bytes.Equal(data, check) {
		return errors.New("BACKUP_VERIFY")
	}
	if password != "" {
		plain, err := backup.Open(check, password)
		clear(plain)
		if err != nil {
			return errors.New("BACKUP_VERIFY")
		}
	}
	if expected != "" {
		old, err := readArchive(path)
		if err != nil || fileDigest(old) != expected {
			return errors.New("BACKUP_CHANGED")
		}
	}
	if err = os.Rename(tmp, path); err != nil {
		return errors.New("BACKUP_WRITE")
	}
	return nil
}
