package selfupdate

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

// LockedFile holds the executable and its parent directories against replacement.
// Keep it open from the first byte of verification until the process starts.
type LockedFile struct {
	*os.File
	parents []syscall.Handle
}

func (f *LockedFile) Close() error {
	var err error
	if f.File != nil {
		err = f.File.Close()
		f.File = nil
	}
	for _, h := range f.parents {
		err = errors.Join(err, syscall.CloseHandle(h))
	}
	f.parents = nil
	return err
}

// LockExecutable accepts only an absolute path on a fixed local drive.
func LockExecutable(path string) (*LockedFile, error) {
	if len(path) <= 3 || !filepath.IsAbs(path) || len(filepath.VolumeName(path)) != 2 ||
		path != filepath.Clean(path) || !filepath.IsLocal(path[3:]) || strings.Contains(path[2:], ":") {
		return nil, os.ErrInvalid
	}
	root, err := syscall.UTF16PtrFromString(path[:3])
	if err != nil {
		return nil, err
	}
	// A mapped network share also has a drive letter.
	driveType := syscall.NewLazyDLL("kernel32.dll").NewProc("GetDriveTypeW")
	kind, _, _ := driveType.Call(uintptr(unsafe.Pointer(root))) // #nosec G103 -- UTF-16 string is live for this call.
	const driveFixed = 3
	if kind != driveFixed {
		return nil, os.ErrInvalid
	}
	return lockBelow(path[:3], path[3:])
}

func lockBelow(current, relative string) (*LockedFile, error) {
	path := filepath.Join(current, relative)
	locked := &LockedFile{}
	for _, part := range strings.Split(relative, `\`) {
		current = filepath.Join(current, part)
		h, err := lockComponent(current, current != path)
		if err != nil {
			_ = locked.Close()
			return nil, &os.PathError{Op: "lock", Path: current, Err: err}
		}
		if current == path {
			locked.File = os.NewFile(uintptr(h), path)
		} else {
			locked.parents = append(locked.parents, h)
		}
	}
	return locked, nil
}

func lockComponent(path string, directory bool) (syscall.Handle, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	// Open each component itself, then inspect the handle. A separate path
	// attribute check before opening would race a junction replacement.
	flags := uint32(syscall.FILE_FLAG_OPEN_REPARSE_POINT | syscall.FILE_FLAG_BACKUP_SEMANTICS)
	access := uint32(syscall.GENERIC_READ)
	if directory {
		// FILE_TRAVERSE participates in Windows sharing checks without
		// asking for a directory listing. Attribute-only access does not.
		access = 0x20 // FILE_TRAVERSE
	}
	h, err := syscall.CreateFile(name, access, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, flags, 0)
	if err != nil {
		return 0, err
	}
	var info syscall.ByHandleFileInformation
	err = syscall.GetFileInformationByHandle(h, &info)
	if err != nil || info.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 ||
		(info.FileAttributes&syscall.FILE_ATTRIBUTE_DIRECTORY != 0) != directory {
		_ = syscall.CloseHandle(h)
		return 0, os.ErrInvalid
	}
	return h, nil
}
