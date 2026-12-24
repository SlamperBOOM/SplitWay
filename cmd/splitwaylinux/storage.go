//go:build (linux && !android) || darwin

package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"splitway/internal/ipc"
	"splitway/internal/platform/linux"
	"splitway/internal/profile"
	"splitway/internal/store"
)

// A fresh 256-bit key per installation lives in Secret Service. Only its
// random reference goes into the config directory. Re-read it at every
// operation so locking the desktop keyring also locks new connections.
type desktopKey struct {
	l       *library
	purpose string
}

// Store creates one protector for the current document and its backup.
// A keyring refusal applies to both. A corrupt file can still be recovered.
// Neither the key nor a refusal is retained across separate user requests.
type documentKey struct {
	desktopKey
	keyErr error
}

func (k desktopKey) aead(create bool) (cipher.AEAD, error) {
	meta := store.New(k.l.data.Dir)
	var ref string
	found, err := meta.Load("keyref", 1, &ref)
	if err != nil || found && !profileIDPattern.MatchString(ref) {
		return nil, errSecret
	}
	var key []byte
	if !found {
		if !create {
			return nil, errSecret
		}
		ref = store.NewID()
		key = make([]byte, 32)
		rand.Read(key)
		defer clear(key)
		if k.l.vault.put(ref, base64.StdEncoding.EncodeToString(key)) != nil {
			return nil, errSecret
		}
		if err := meta.Save("keyref", 1, ref); err != nil {
			_ = k.l.vault.remove(ref)
			return nil, errSecret
		}
	} else {
		encoded, e := k.l.vault.get(ref)
		if e != nil {
			return nil, errSecret
		}
		key, err = base64.StdEncoding.DecodeString(encoded)
		defer clear(key)
		if err != nil || len(key) != 32 {
			return nil, errSecret
		}
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, errSecret
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func (k desktopKey) Protect(b []byte) ([]byte, error) {
	c, err := k.aead(true)
	if err != nil {
		return nil, err
	}
	return c.Seal(nil, nil, b, []byte("splitway/v1/"+k.purpose)), nil // #nosec G407 -- NewGCMWithRandomNonce generates the nonce and requires nil here.
}
func (k desktopKey) Unprotect(b []byte) ([]byte, error) {
	// Credential blobs have no backup and share a long-lived protector.
	doc := documentKey{desktopKey: k}
	return doc.Unprotect(b)
}

func (k *documentKey) Unprotect(b []byte) ([]byte, error) {
	if k.keyErr != nil {
		return nil, k.keyErr
	}
	c, err := k.aead(false)
	if err != nil {
		k.keyErr = err
		return nil, err
	}
	plain, err := c.Open(nil, nil, b, []byte("splitway/v1/"+k.purpose))
	if err != nil {
		return nil, errSecret
	}
	return plain, nil
}

// open runs under the desktop's data lock. Only the original preview used a
// plain JSON array here. Its entries are accepted only if their UUID and
// server match an actual VLESS link in this user's keyring. Write all new
// credentials before replacing the old metadata in one rename.
func (l *library) open() error {
	if l.initialized {
		return nil
	}
	if err := l.data.RecoverRestore(l.secrets); err != nil {
		return err
	}
	meta := store.New(l.data.Dir)
	var raw json.RawMessage
	found, err := meta.Load("profiles", 1, &raw)
	if err != nil {
		return err
	}
	if found && len(raw) > 0 && raw[0] != '"' {
		var old []Profile
		if json.Unmarshal(raw, &old) != nil {
			return errSecret
		}
		if err = l.migrate(old); err != nil {
			return err
		}
	}
	l.initialized = true
	return nil
}

func (l *library) migrate(old []Profile) error {
	converted := make([]profile.Profile, 0, len(old))
	committed := false
	defer func() {
		if !committed {
			for _, p := range converted {
				_ = l.secrets.Delete(p.SecretRef)
			}
		}
	}()
	seen := make(map[string]bool)
	for _, p := range old {
		if !profileIDPattern.MatchString(p.ID) || seen[p.ID] || p.Protocol != profile.VLESS || !validDisplayName(p.Name) {
			return errSecret
		}
		seen[p.ID] = true
		link, err := l.vault.get(p.ID)
		if err != nil {
			return errSecret
		}
		parsed, values, err := linux.ParseVLESS(link)
		if err != nil || parsed.Server() != p.Server {
			return errSecret
		}
		parsed.ID, parsed.Name, parsed.PolicyID, parsed.KillSwitch = p.ID, p.Name, p.PolicyID, p.KillSwitch
		parsed.CreatedAt, parsed.UpdatedAt = p.CreatedAt, p.UpdatedAt
		parsed.SecretRef, err = l.secrets.Put(values)
		if err != nil {
			return libraryError(err)
		}
		converted = append(converted, parsed)
	}
	if err := l.data.Save("profiles", 1, converted); err != nil {
		return libraryError(err)
	}
	committed = true
	for _, p := range old {
		_ = l.vault.remove(p.ID)
	}
	return nil
}

// invoke calls the portable IPC handlers in this process only. Neither
// the router nor the keyring is exposed on the privileged service socket.
func invoke[T any](ctx context.Context, r *ipc.Router, method string, params any) (T, error) {
	var zero T
	body, err := json.Marshal(params)
	if err != nil {
		return zero, err
	}
	req, err := json.Marshal(ipc.Request{V: ipc.ProtocolVersion, ID: "local", Method: method, Params: body})
	if err != nil {
		return zero, err
	}
	resp := r.Dispatch(ctx, req)
	if resp.Error != nil {
		return zero, resp.Error
	}
	if result, ok := resp.Result.(T); ok {
		return result, nil
	}
	b, err := json.Marshal(resp.Result)
	if err != nil {
		return zero, err
	}
	err = json.Unmarshal(b, &zero)
	return zero, err
}

func (l *library) autostart(enabled bool) error {
	dir := filepath.Join(filepath.Dir(l.data.Dir), "autostart")
	path := filepath.Join(dir, "splitway.desktop")
	if !enabled {
		err := os.Remove(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".splitway-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString("[Desktop Entry]\nType=Application\nName=SplitWay\nExec=/usr/bin/splitway --autostart\nTryExec=/usr/bin/splitway\nIcon=" + desktopID + "\nStartupWMClass=" + desktopID + "\nX-GNOME-Autostart-enabled=true\n")
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
