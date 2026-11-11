package windows

import (
	"errors"
	"unsafe"

	win "golang.org/x/sys/windows"
)

// DPAPI encrypts with machine-scope DPAPI so the SYSTEM service can read what it wrote.
// Limit (research R9): any local administrator can decrypt; the secrets directory ACL
// keeps unprivileged users out.
type DPAPI struct{}

// Protect encrypts b.
func (DPAPI) Protect(b []byte) ([]byte, error) {
	return crypt(b, true)
}

// Unprotect decrypts b.
func (DPAPI) Unprotect(b []byte) ([]byte, error) {
	return crypt(b, false)
}

func crypt(b []byte, protect bool) ([]byte, error) {
	if len(b) == 0 {
		return nil, errors.New("dpapi: empty input")
	}
	in := win.DataBlob{Size: uint32(len(b)), Data: &b[0]} // #nosec G115 -- secrets are small
	var out win.DataBlob
	const flags = win.CRYPTPROTECT_LOCAL_MACHINE | win.CRYPTPROTECT_UI_FORBIDDEN
	var err error
	if protect {
		err = win.CryptProtectData(&in, nil, nil, 0, nil, flags, &out)
	} else {
		err = win.CryptUnprotectData(&in, nil, nil, 0, nil, win.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if err != nil {
		return nil, err
	}
	defer win.LocalFree(win.Handle(unsafe.Pointer(out.Data))) //nolint:errcheck,gosec // DPAPI output buffer is LocalAlloc'd
	res := make([]byte, out.Size)
	copy(res, unsafe.Slice(out.Data, out.Size)) //nolint:gosec // bounded by out.Size from DPAPI
	return res, nil
}

// SecureDir replaces the DACL of dir with a protected one granting full access to SYSTEM and
// Administrators only; children inherit it.
func SecureDir(dir string) error {
	sd, err := win.SecurityDescriptorFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return win.SetNamedSecurityInfo(dir, win.SE_FILE_OBJECT,
		win.DACL_SECURITY_INFORMATION|win.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
}
