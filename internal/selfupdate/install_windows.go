package selfupdate

import (
	"os"
	"path/filepath"
)

// Only the helper uses Burn's raw exit codes. The GUI receives this small set.
const (
	Success    = 0
	Failed     = 1
	Cancelled  = 2
	Reboot     = 3
	ResultFlag = "--update-result"
	Helper     = "splitway-update.exe"
)

func CacheDir() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "Splitway", "updates"), nil
}
