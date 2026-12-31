package ipc

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
	"splitway/internal/backup"
	"splitway/internal/profile"
	"splitway/internal/store"
	"sync"
	"time"
)

type BackupGrant struct {
	SID     string
	Digest  string
	Profile string
	Auto    bool
}
type BackupRequest struct {
	Token    string
	Password string
	Profile  string
	Previous string
	Probe    bool
	Auto     bool
}
type BackupData struct {
	Content string
	Digest  string
}

func (p BackupRequest) Grant(sid string) BackupGrant {
	return BackupGrant{SID: sid, Digest: fmt.Sprintf("%x", sha256.Sum256([]byte(p.Token+"\x00"+p.Password))), Profile: p.Profile, Auto: p.Auto}
}
func grantName(sid string) string { return fmt.Sprintf("backup-%x", sha256.Sum224([]byte(sid))) }

type backupAccess struct {
	mu      sync.Mutex
	db      *store.Store
	pending map[BackupGrant]time.Time
}

func (a *backupAccess) issue(ctx context.Context, g BackupGrant) (bool, error) {
	if err := requireShareHelper(ctx); err != nil {
		return false, err
	}
	if g.SID == "" || !shareRevision.MatchString(g.Digest) || g.Profile != "" && (!shareID.MatchString(g.Profile) || g.Auto) {
		return false, Errorf(CodeBadRequest, "invalid operation")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for key, t := range a.pending {
		if time.Now().After(t) {
			delete(a.pending, key)
		}
	}
	a.pending[g] = time.Now().Add(2 * time.Minute)
	return true, nil
}
func (a *backupAccess) authorize(ctx context.Context, p BackupRequest, activate bool) error {
	who := caller(ctx)
	denied := Errorf(CodeInsufficientRights, "BACKUP_ADMIN_REQUIRED")
	if !who.InstalledUI || who.SID == "" || !shareID.MatchString(p.Token) {
		return denied
	}
	g := p.Grant(who.SID)
	a.mu.Lock()
	defer a.mu.Unlock()
	if expiry, ok := a.pending[g]; ok && time.Now().Before(expiry) {
		if activate && p.Auto {
			delete(a.pending, g)
			return a.db.Save(grantName(who.SID), 1, g.Digest)
		}
		if !activate {
			if !p.Auto {
				delete(a.pending, g)
			}
			return nil
		}
	}
	if p.Auto && !activate && p.Profile == "" {
		var digest string
		if ok, err := a.db.Load(grantName(who.SID), 1, &digest); err == nil && ok && digest == g.Digest {
			return nil
		}
	}
	return denied
}
func registerPortable(r *Router, repos backup.Repos, version string) {
	a := &backupAccess{pending: map[BackupGrant]time.Time{}}
	if repos.Settings != nil {
		a.db = repos.Settings.Store
	}
	Register(r, "backup.approve", a.issue)
	Register(r, "backup.activate", func(ctx context.Context, p BackupRequest) (bool, error) {
		if !p.Auto {
			return false, Errorf(CodeBadRequest, "automatic backup not selected")
		}
		err := a.authorize(ctx, p, true)
		return err == nil, err
	})
	Register(r, "backup.disable", func(ctx context.Context, _ struct{}) (bool, error) {
		who := caller(ctx)
		if !who.InstalledUI || who.SID == "" {
			return false, Errorf(CodeInsufficientRights, "installed UI required")
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		for k := range a.pending {
			if k.SID == who.SID {
				delete(a.pending, k)
			}
		}
		return true, a.db.Delete(grantName(who.SID))
	})
	Register(r, "backup.summary", func(_ context.Context, _ struct{}) (BackupView, error) {
		return localView(repos)
	})
	Register(r, "backup.portable", func(ctx context.Context, p BackupRequest) (BackupData, error) {
		var out BackupData
		if err := a.authorize(ctx, p, false); err != nil {
			return out, err
		}
		if p.Profile != "" {
			item, err := repos.Profiles.Get(p.Profile)
			if err != nil {
				return out, Errorf(CodeNotFound, "profile")
			}
			sec, err := repos.Secrets.Get(item.SecretRef)
			if err != nil {
				return out, Errorf(CodeProfileInvalid, "missing keys")
			}
			out.Content, err = profile.Portable(item, sec)
			if err != nil {
				return BackupData{}, Errorf(CodeProfileInvalid, "incomplete profile")
			}
			return out, nil
		}
		if err := (&BackupExportParams{Password: p.Password}).Validate(); err != nil {
			return out, Errorf(CodeBadRequest, "password")
		}
		payload, err := repos.Collect(version)
		if err != nil {
			return out, Errorf(CodeBackupDamaged, "cannot collect")
		}
		out.Digest, err = payload.Fingerprint()
		if err != nil {
			return out, err
		}
		if p.Probe || p.Previous == out.Digest {
			return out, nil
		}
		if err = payload.Check(); err != nil {
			return out, Errorf(CodeProfileInvalid, "incomplete profile")
		}
		plain, err := json.Marshal(payload)
		if err != nil {
			return out, err
		}
		defer clear(plain)
		file, err := backup.SealContext(ctx, plain, p.Password)
		if err != nil {
			return out, err
		}
		if len(file) > MaxBackupSize {
			return out, Errorf(CodeBackupTooLarge, "6 MiB")
		}
		out.Content = string(file)
		return out, nil
	})
}

type BackupView struct {
	Profiles, Policies, Lists []string
	Created                   string
	Version                   string
	Clean                     bool
}

func localView(r backup.Repos) (BackupView, error) {
	var v BackupView
	ps, err := r.Profiles.List()
	if err != nil {
		return v, err
	}
	pol, err := r.Policies.ListPolicies()
	if err != nil {
		return v, err
	}
	ls, err := r.Policies.Lists()
	if err != nil {
		return v, err
	}
	for _, p := range ps {
		v.Profiles = append(v.Profiles, p.Name)
	}
	for _, p := range pol {
		v.Policies = append(v.Policies, p.Name)
	}
	for _, l := range ls {
		v.Lists = append(v.Lists, l.Name)
	}
	s, err := r.Settings.Get()
	v.Clean = len(ps)+len(pol)+len(ls) == 0 && reflect.DeepEqual(s, store.Settings{Language: "system", UpdateCheck: "unset"})
	return v, err
}
