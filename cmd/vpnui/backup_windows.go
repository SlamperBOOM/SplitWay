package main

import (
	"context"
	"encoding/json"
	"errors"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"splitway/internal/backup"
	"splitway/internal/ipc"
	"splitway/internal/profile"
	"splitway/internal/store"
	"strings"
	"sync"
	"time"
	"unsafe"
)

type backupState struct {
	sync.Mutex
	save, opened, reviewed, restored, folder string
	loaded                                   bool
	job                                      backupJob
	status                                   BackupStatus
	candidate                                string
	since                                    time.Time
}
type BackupStatus struct {
	Enabled             bool
	Path, Last, Problem string
}
type backupJob struct {
	Path, Last, File, Revision string
	Request                    ipc.BackupRequest
}

func jobPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "Splitway", "backup-job.bin"), nil
}

// User-scope DPAPI. Neither password nor grant is part of the portable settings.
func protectJob(b []byte, seal bool) ([]byte, error) {
	if len(b) == 0 || len(b) > 1<<20 {
		return nil, errors.New("BACKUP_JOB")
	}
	in := windows.DataBlob{Size: uint32(len(b)), Data: &b[0]} // #nosec G115 -- bounded above
	var out windows.DataBlob
	var err error
	if seal {
		err = windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		err = windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data))) //nolint:errcheck,gosec // DPAPI buffer
	src := unsafe.Slice(out.Data, int(out.Size))                      // #nosec G103 -- DPAPI owns exactly out.Size bytes until LocalFree.
	defer clear(src)
	return append([]byte(nil), src...), nil
}
func (j backupJob) persist() error {
	path, err := jobPath()
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := json.Marshal(j)
	if err != nil {
		return err
	}
	defer clear(data)
	protected, err := protectJob(data, true)
	if err != nil {
		return err
	}
	return verifiedWrite(path, protected, "", "")
}
func (s *backupState) load() {
	if s.loaded {
		return
	}
	s.loaded = true
	path, err := jobPath()
	if err != nil {
		s.status.Problem = "BACKUP_JOB"
		return
	}
	b, err := readArchive(path)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	data, err := protectJob(b, false)
	defer clear(data)
	var j backupJob
	if err != nil || json.Unmarshal(data, &j) != nil || !j.Request.Auto || j.Path == "" {
		s.status.Problem = "BACKUP_JOB"
		return
	}
	s.set(j)
}
func (s *backupState) set(j backupJob) {
	s.job = j
	s.loaded = true
	s.candidate = ""
	s.status = BackupStatus{Enabled: j.Path != "", Path: j.Path, Last: j.Last}
}
func (v *VPN) BackupStatus() BackupStatus {
	s := &v.backups
	s.Lock()
	defer s.Unlock()
	s.load()
	return s.status
}
func (v *VPN) DisableBackup() error {
	s := &v.backups
	s.Lock()
	defer s.Unlock()
	return v.disableJob()
}
func (v *VPN) disableJob() error {
	var ok bool
	if err := v.call("backup.disable", nil, &ok); err != nil {
		return err
	}
	v.backups.set(backupJob{})
	path, err := jobPath()
	if err != nil {
		return err
	}
	if err = os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		v.backups.status.Problem = "BACKUP_JOB"
		return errors.New("BACKUP_JOB")
	}
	return nil
}
func (v *VPN) startJob(j backupJob) error {
	var ok bool
	if err := v.call("backup.activate", j.Request, &ok); err != nil {
		return err
	}
	if err := j.persist(); err != nil {
		_ = v.disableJob()
		return errors.New("BACKUP_JOB")
	}
	v.backups.set(j)
	return nil
}
func (v *VPN) backupLoop(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			v.checkBackup(now, v.call)
		}
	}
}
func (v *VPN) checkBackup(now time.Time, call func(string, any, any) error) {
	s := &v.backups
	if !s.TryLock() {
		return
	}
	defer s.Unlock()
	s.load()
	if !s.status.Enabled {
		return
	}
	j := s.job
	req := j.Request
	req.Probe = true
	var data ipc.BackupData
	if err := call("backup.portable", req, &data); err != nil {
		s.status.Problem = "BACKUP_JOB"
		return
	}
	if data.Digest == j.Revision {
		s.candidate = ""
		s.status.Problem = ""
		return
	}
	if s.candidate != data.Digest {
		s.candidate = data.Digest
		s.since = now
		return
	}
	if now.Sub(s.since) < time.Minute {
		return
	}
	req.Probe = false
	req.Previous = j.Revision
	if err := call("backup.portable", req, &data); err != nil {
		s.status.Problem = "BACKUP_JOB"
		return
	}
	if data.Digest != s.candidate || data.Content == "" {
		s.candidate = ""
		return
	}
	b := []byte(data.Content)
	if err := verifiedWrite(j.Path, b, req.Password, j.File); err != nil {
		s.status.Problem = err.Error()
		return
	}
	j.File = fileDigest(b)
	j.Revision = data.Digest
	j.Last = time.Now().Format(time.RFC3339)
	s.set(j)
	if j.persist() != nil {
		s.status.Problem = "BACKUP_JOB"
	}
}
func (v *VPN) approveBackup(password, id string, auto bool) (ipc.BackupRequest, error) {
	p := ipc.BackupRequest{Token: store.NewID(), Password: password, Profile: id, Auto: auto}
	if v.windowActive == nil || !v.windowActive() {
		return p, errors.New("BACKUP_CANCELED")
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return p, err
	}
	grant := p.Grant(user.User.Sid.String())
	code := elevateShare(shareApproval{Backup: &grant, Action: "backup"})
	if code == shareCanceled {
		return p, errors.New("BACKUP_CANCELED")
	}
	if code != shareCopied {
		return p, errors.New("BACKUP_ADMIN_REQUIRED")
	}
	return p, nil
}
func (v *VPN) BackupSummary() (ipc.BackupView, error) {
	var view ipc.BackupView
	err := v.call("backup.summary", nil, &view)
	return view, err
}

type BackupDestination struct {
	Path   string
	System bool
}

func (v *VPN) ChooseDestination() (BackupDestination, error) {
	path, err := v.app.Dialog.SaveFile().SetFilename("backup.splitway-backup").AddFilter(tr(v.lang(), "dialog.backupFiles"), "*.splitway-backup").PromptForSingleSelection()
	s := &v.backups
	s.Lock()
	defer s.Unlock()
	s.save = path
	return BackupDestination{path, strings.EqualFold(filepath.VolumeName(path), os.Getenv("SystemDrive"))}, err
}

type BackupReceipt struct {
	Path    string
	Size    int
	Warning string
}

func (v *VPN) SaveArchive(password string, auto bool) (BackupReceipt, error) {
	var receipt BackupReceipt
	s := &v.backups
	s.Lock()
	defer s.Unlock()
	s.load()
	if s.save == "" {
		return receipt, errors.New("BACKUP_WRITE")
	}
	req, err := v.approveBackup(password, "", auto)
	if err != nil {
		return receipt, err
	}
	var data ipc.BackupData
	v.app.Event.Emit("backup.stage", "write")
	if err = v.call("backup.portable", req, &data); err != nil {
		return receipt, err
	}
	v.app.Event.Emit("backup.stage", "verify")
	b := []byte(data.Content)
	if err = verifiedWrite(s.save, b, password, ""); err != nil {
		return receipt, err
	}
	receipt.Path = s.save
	receipt.Size = len(b)
	s.folder = filepath.Dir(s.save)
	if auto {
		err = v.startJob(backupJob{Path: s.save, Request: req, File: fileDigest(b), Revision: data.Digest, Last: time.Now().Format(time.RFC3339)})
	} else if strings.EqualFold(s.job.Path, s.save) {
		err = v.disableJob()
	}
	if err != nil {
		receipt.Warning = "BACKUP_JOB"
	}
	s.save = ""
	return receipt, nil
}
func (v *VPN) OpenBackupFolder() error {
	s := &v.backups
	s.Lock()
	dir := s.folder
	s.Unlock()
	if dir == "" {
		return errors.New("BACKUP_WRITE")
	}
	path, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, nil, path, nil, nil, windows.SW_SHOWNORMAL)
}
func (v *VPN) PreviewBackup(password string) (ipc.BackupView, error) {
	var view ipc.BackupView
	s := &v.backups
	s.Lock()
	defer s.Unlock()
	s.reviewed = ""
	b, err := readArchive(s.opened)
	if err != nil {
		return view, err
	}
	err = v.call("backup.preview", ipc.BackupImportParams{Content: string(b), Password: password, Mode: backup.Merge}, &view)
	if err == nil {
		s.reviewed = fileDigest(b)
	}
	return view, err
}
func (v *VPN) ImportBackup(password, mode string) (backup.Counts, error) {
	s := &v.backups
	s.Lock()
	defer s.Unlock()
	s.load()
	var n backup.Counts
	b, err := readArchive(s.opened)
	if err != nil || fileDigest(b) != s.reviewed {
		return n, errors.New("BACKUP_CHANGED")
	}
	err = v.call("backup.import", ipc.BackupImportParams{Content: string(b), Password: password, Mode: backup.Mode(mode)}, &n)
	if err == nil {
		s.restored = s.reviewed
		// The job lock also covers the import. Failed imports retain the previous consent.
		if s.status.Enabled {
			if v.disableJob() != nil {
				s.set(backupJob{})
				s.status.Problem = "BACKUP_JOB"
			}
		}
		go v.refresh()
	}
	return n, err
}
func (v *VPN) EnableRestoredBackup(password string) error {
	s := &v.backups
	s.Lock()
	defer s.Unlock()
	b, err := readArchive(s.opened)
	if err != nil || s.restored != fileDigest(b) {
		return errors.New("BACKUP_CHANGED")
	}
	plain, err := backup.Open(b, password)
	if err != nil {
		return err
	}
	defer clear(plain)
	var payload backup.Payload
	if err = json.Unmarshal(plain, &payload); err != nil {
		return errors.New("BACKUP_DAMAGED")
	}
	digest, err := payload.Fingerprint()
	if err != nil {
		return err
	}
	req, err := v.approveBackup(password, "", true)
	if err != nil {
		return err
	}
	return v.startJob(backupJob{Path: s.opened, File: s.restored, Revision: digest, Request: req, Last: payload.CreatedAt.Format(time.RFC3339)})
}
func (v *VPN) SaveProfileFile(id string) (bool, error) {
	ps, err := v.ListProfiles()
	if err != nil {
		return false, err
	}
	ext := ""
	for _, p := range ps {
		if p.ID == id {
			ext = profile.Extension(p.Protocol)
		}
	}
	if ext == "" {
		return false, errors.New("PROFILE_INVALID")
	}
	path, err := v.app.Dialog.SaveFile().SetFilename("profile"+ext).AddFilter("VPN", "*"+ext).PromptForSingleSelection()
	if err != nil || path == "" {
		return false, err
	}
	req, err := v.approveBackup("", id, false)
	if err != nil {
		return false, err
	}
	var data ipc.BackupData
	if err = v.call("backup.portable", req, &data); err != nil {
		return false, err
	}
	if err = verifiedWrite(path, []byte(data.Content), "", ""); err != nil {
		return false, err
	}
	return true, nil
}
