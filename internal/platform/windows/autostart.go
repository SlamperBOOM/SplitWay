package windows

import (
	"errors"

	"golang.org/x/sys/windows/registry"
)

// Autostart is a value under a Run key: Windows starts Command at logon while it exists.
// The service runs as SYSTEM, so it uses HKLM (every user's logon); tests use HKCU.
type Autostart struct {
	Root    registry.Key
	Path    string // e.g. Software\Microsoft\Windows\CurrentVersion\Run
	Name    string
	Command string // quoted executable path and arguments
}

// GUIAutostart starts the GUI at every user's logon (FR-024 "start with Windows").
func GUIAutostart(guiExe string) Autostart {
	return Autostart{
		Root:    registry.LOCAL_MACHINE,
		Path:    `Software\Microsoft\Windows\CurrentVersion\Run`,
		Name:    "CustomVPNClient",
		Command: `"` + guiExe + `" --tray`, // start hidden in the tray
	}
}

// Set adds (on) or removes (off) the value; removing a missing value is not an error.
func (a Autostart) Set(on bool) error {
	k, _, err := registry.CreateKey(a.Root, a.Path, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close() //nolint:errcheck
	if on {
		return k.SetStringValue(a.Name, a.Command)
	}
	if err := k.DeleteValue(a.Name); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}
