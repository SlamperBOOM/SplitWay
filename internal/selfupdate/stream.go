package selfupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
)

// CopyVerified checks the exact length and SHA-256 from an authenticated manifest.
// The destination is staging space only. Never install it before this returns nil.
func CopyVerified(ctx context.Context, r io.Reader, dst io.Writer, m Manifest, progress func(int64, int64)) error {
	if m.Size <= 0 || m.Size > MaxSize || !digest.MatchString(m.SHA256) {
		return errors.New("invalid release manifest")
	}
	h := sha256.New()
	w := io.MultiWriter(dst, h)
	buf := make([]byte, 128<<10)
	var n int64
	for n < m.Size {
		if err := ctx.Err(); err != nil {
			return err
		}
		size := min(int64(len(buf)), m.Size-n)
		nn, err := io.ReadFull(r, buf[:size])
		if err != nil {
			return errors.New("incomplete installer")
		}
		if _, err := w.Write(buf[:nn]); err != nil {
			return err
		}
		n += int64(nn)
		if progress != nil {
			progress(n, m.Size)
		}
	}
	if _, err := io.ReadFull(r, buf[:1]); err != io.EOF || hex.EncodeToString(h.Sum(nil)) != m.SHA256 {
		return errors.New("invalid installer")
	}
	return ctx.Err()
}
