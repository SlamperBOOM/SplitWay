// Package backup seals profiles, keys, policies, rule lists and settings into one
// password-protected file and restores them (feature 003 User Story 9, contracts/backup-format.md).
package backup

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// Errors of Seal and Open.
var (
	ErrPassword = errors.New("wrong backup password")
	ErrDamaged  = errors.New("the backup file is damaged")
	ErrNewer    = errors.New("the backup was made by a newer version of Splitway")
	// ErrOlder is a backup of format 1 (policies with two lists), which 004 cannot restore (FR-011).
	ErrOlder         = errors.New("This backup is from an older version of Splitway and cannot be restored.") //nolint:staticcheck // shown to the user as is (004 spec US3)
	ErrShortPassword = fmt.Errorf("the backup password must have at least %d characters", MinPassword)
)

// MinPassword is the shortest accepted password, in characters (FR-019).
const MinPassword = 10

const (
	format   = "cvpn-backup" // the old name; kept so backups made by CustomVPNClient still open
	version  = 2             // 2: one list per policy, optional profile policy (feature 004)
	kdfName  = "argon2id"
	checkMsg = "cvpn-backup check"
)

// random is the source of salt and nonce; tests replace it for the golden file.
var random io.Reader = rand.Reader

type kdf struct {
	Name string `json:"name"`
	T    uint32 `json:"t"`
	MKiB uint32 `json:"mKiB"`
	P    uint8  `json:"p"`
	Salt string `json:"salt"`
}

type envelope struct {
	Format     string `json:"format"`
	Version    int    `json:"version"`
	KDF        kdf    `json:"kdf"`
	Check      string `json:"check"`
	Nonce      string `json:"nonce"`
	Ciphertext string `json:"ciphertext"`
	SHA256     string `json:"sha256"`
}

var b64 = base64.StdEncoding.Strict()

// digest is the hex SHA-256 of e with the sha256 field empty.
func (e envelope) digest() string {
	e.SHA256 = ""
	b, _ := json.Marshal(e)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// aad is the authenticated header: e without ciphertext and sha256.
func (e envelope) aad() []byte {
	e.Ciphertext, e.SHA256 = "", ""
	b, _ := json.Marshal(e)
	return b
}

// Released archives use 64 MiB. A single service-wide slot covers both directions
// and is held until Argon2id actually returns (it has no cancellation primitive).
const maxKDFKiB = 64 * 1024

var kdfSlot = make(chan struct{}, 1)

func keys(ctx context.Context, password string, salt []byte, k kdf) (enc, check []byte, err error) {
	select {
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	case kdfSlot <- struct{}{}:
	}
	defer func() { <-kdfSlot }()
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	key := argon2.IDKey([]byte(password), salt, k.T, k.MKiB, k.P, 64)
	mac := hmac.New(sha256.New, key[32:])
	mac.Write([]byte(checkMsg))
	clear(key[32:])
	if err := ctx.Err(); err != nil {
		clear(key)
		return nil, nil, err
	}
	return key[:32], mac.Sum(nil)[:16], nil
}

func gcm(key []byte) cipher.AEAD {
	b, _ := aes.NewCipher(key) // 32-byte key: never fails
	a, _ := cipher.NewGCM(b)
	return a
}

// Seal encrypts plain under password into a .splitway-backup file.
func Seal(plain []byte, password string) ([]byte, error) {
	return SealContext(context.Background(), plain, password)
}

// SealContext is Seal with a cancellable wait for the service's key derivation budget.
func SealContext(ctx context.Context, plain []byte, password string) ([]byte, error) {
	if utf8.RuneCountInString(password) < MinPassword {
		return nil, ErrShortPassword
	}
	salt, nonce := make([]byte, 16), make([]byte, 12)
	if _, err := io.ReadFull(random, salt); err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(random, nonce); err != nil {
		return nil, err
	}
	k := kdf{Name: kdfName, T: 3, MKiB: maxKDFKiB, P: 4, Salt: b64.EncodeToString(salt)}
	enc, check, err := keys(ctx, password, salt, k)
	if err != nil {
		return nil, err
	}
	defer clear(enc)
	e := envelope{Format: format, Version: version, KDF: k, Check: b64.EncodeToString(check), Nonce: b64.EncodeToString(nonce)}
	e.Ciphertext = b64.EncodeToString(gcm(enc).Seal(nil, nonce, plain, e.aad()))
	e.SHA256 = e.digest()
	return json.Marshal(e)
}

// Open checks and decrypts a .splitway-backup file. A wrong password gives ErrPassword, any change
// to the file ErrDamaged, a file from a newer format ErrNewer, from an older one ErrOlder.
func Open(file []byte, password string) ([]byte, error) {
	return OpenContext(context.Background(), file, password)
}

// OpenContext is Open with a cancellable wait for the service's key derivation budget.
func OpenContext(ctx context.Context, file []byte, password string) ([]byte, error) {
	var e envelope
	dec := json.NewDecoder(bytes.NewReader(file))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&e); err != nil || dec.More() {
		return nil, ErrDamaged
	}
	switch {
	case e.Format != format, subtle.ConstantTimeCompare([]byte(e.digest()), []byte(e.SHA256)) != 1:
		return nil, ErrDamaged // checked first: a changed version byte is damage, not another version
	case e.Version > version:
		return nil, ErrNewer
	case e.Version < version:
		return nil, ErrOlder
	}
	k := e.KDF
	salt, err1 := b64.DecodeString(k.Salt)
	check, err2 := b64.DecodeString(e.Check)
	nonce, err3 := b64.DecodeString(e.Nonce)
	ct, err4 := b64.DecodeString(e.Ciphertext)
	if errors.Join(err1, err2, err3, err4) != nil || k.Name != kdfName || len(salt) < 16 || len(nonce) != 12 || len(check) != 16 ||
		k.T < 1 || k.T > 10 || k.MKiB < 8*1024 || k.MKiB > maxKDFKiB || k.P < 1 || k.P > 16 {
		return nil, ErrDamaged
	}
	enc, want, err := keys(ctx, password, salt, k)
	if err != nil {
		return nil, err
	}
	defer clear(enc)
	if !hmac.Equal(check, want) {
		return nil, ErrPassword
	}
	plain, err := gcm(enc).Open(nil, nonce, ct, e.aad())
	if err != nil {
		return nil, ErrDamaged
	}
	return plain, nil
}
