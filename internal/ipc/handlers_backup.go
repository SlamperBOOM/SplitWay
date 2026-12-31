package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"unicode/utf8"

	"splitway/internal/backup"
	"splitway/internal/policy"
	"splitway/internal/profile"
)

// Backup error codes (contracts/ipc-additions.md).
const (
	CodeBackupPassword = "BACKUP_PASSWORD"
	CodeBackupDamaged  = "BACKUP_DAMAGED"
	CodeBackupNewer    = "BACKUP_NEWER"
	CodeBackupTooLarge = "BACKUP_TOO_LARGE"
)

// MaxBackupSize keeps a backup file below the IPC message limit, with room for JSON escaping.
const MaxBackupSize = 6 << 20

// BackupExportParams are the params of backup.export.
type BackupExportParams struct {
	Password string `json:"password"`
}

// Validate requires a password of at least backup.MinPassword characters.
func (p *BackupExportParams) Validate() error {
	if utf8.RuneCountInString(p.Password) < backup.MinPassword {
		return backup.ErrShortPassword
	}
	return nil
}

// BackupImportParams are the params of backup.import.
type BackupImportParams struct {
	Content  string      `json:"content"`
	Password string      `json:"password"`
	Mode     backup.Mode `json:"mode"`
}

// Validate requires content, a password and a known mode.
func (p *BackupImportParams) Validate() error {
	switch {
	case p.Content == "", p.Password == "":
		return errors.New("content and password are required")
	case p.Mode != backup.Merge && p.Mode != backup.Replace:
		return errors.New(`mode must be "merge" or "replace"`)
	}
	return nil
}

// BackupExportResult is the backup.export result: the .splitway-backup file.
type BackupExportResult struct {
	Content string `json:"content"`
}

// RegisterBackup adds backup.export and backup.import (003 US9). disconnect ends the session
// before a replace import.
func RegisterBackup(r *Router, repos backup.Repos, clientVersion string, disconnect func() error) {
	registerPortable(r, repos, clientVersion)
	Register(r, "backup.preview", func(ctx context.Context, p BackupImportParams) (BackupView, error) {
		var v BackupView
		data, err := decodeBackup(ctx, p)
		if err != nil {
			return v, err
		}
		local, err := localView(repos)
		if err != nil {
			return v, err
		}
		v.Clean = local.Clean
		v.Created = data.CreatedAt.Format("2006-01-02T15:04:05Z07:00")
		v.Version = data.ClientVersion
		for _, e := range data.Profiles {
			v.Profiles = append(v.Profiles, e.Profile.Name)
		}
		for _, e := range data.Policies {
			v.Policies = append(v.Policies, e.Name)
		}
		for _, e := range data.Lists {
			v.Lists = append(v.Lists, e.Name)
		}
		return v, nil
	})
	Register(r, "backup.export", func(ctx context.Context, p BackupExportParams) (BackupExportResult, error) {
		if err := requireMachineExport(caller(ctx)); err != nil {
			return BackupExportResult{}, err
		}
		payload, err := repos.Collect(clientVersion)
		if err != nil {
			return BackupExportResult{}, err
		}
		plain, err := json.Marshal(payload)
		if err != nil {
			return BackupExportResult{}, err
		}
		file, err := backup.SealContext(ctx, plain, p.Password)
		clear(plain)
		if err != nil {
			return BackupExportResult{}, err
		}
		if len(file) > MaxBackupSize {
			return BackupExportResult{}, Errorf(CodeBackupTooLarge, "the backup would be larger than 6 MiB")
		}
		return BackupExportResult{Content: string(file)}, nil
	})
	Register(r, "backup.import", func(ctx context.Context, p BackupImportParams) (backup.Counts, error) {
		payload, err := decodeBackup(ctx, p)
		if err != nil {
			return backup.Counts{}, err
		}
		if p.Mode == backup.Replace {
			if err := disconnect(); err != nil {
				return backup.Counts{}, err
			}
		}
		n, err := repos.Restore(payload, p.Mode)
		var pe *profile.InvalidError
		var le *policy.InvalidError
		switch {
		case errors.As(err, &pe):
			return backup.Counts{}, Errorf(CodeProfileInvalid, "%s", pe.Msg)
		case errors.As(err, &le) && le.Rule:
			return backup.Counts{}, Errorf(CodeRuleInvalid, "%s", le.Msg)
		case errors.As(err, &le):
			return backup.Counts{}, Errorf(CodeBackupDamaged, "%s", le.Msg)
		}
		return n, err
	})
}

func decodeBackup(ctx context.Context, p BackupImportParams) (backup.Payload, error) {
	if len(p.Content) > MaxBackupSize {
		return backup.Payload{}, Errorf(CodeBackupTooLarge, "the file is larger than 6 MiB: not a backup")
	}
	plain, err := backup.OpenContext(ctx, []byte(p.Content), p.Password)
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return backup.Payload{}, err
	case errors.Is(err, backup.ErrPassword):
		return backup.Payload{}, Errorf(CodeBackupPassword, "%s", err.Error())
	case errors.Is(err, backup.ErrNewer):
		return backup.Payload{}, Errorf(CodeBackupNewer, "%s", err.Error())
	case errors.Is(err, backup.ErrOlder): // 004 FR-011
		return backup.Payload{}, Errorf(CodeBadRequest, "BACKUP_OLDER: %s", err.Error())
	case err != nil:
		return backup.Payload{}, Errorf(CodeBackupDamaged, "%s", err.Error())
	}
	var payload backup.Payload
	err = json.Unmarshal(plain, &payload)
	clear(plain)
	if err != nil {
		return backup.Payload{}, Errorf(CodeBackupDamaged, "the backup content cannot be read")
	}

	if err := payload.Check(); err != nil {
		return backup.Payload{}, Errorf(CodeBackupDamaged, "incomplete backup")
	}
	return payload, nil
}
