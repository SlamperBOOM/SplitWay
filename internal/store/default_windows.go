package store

import (
	"os"
	"path/filepath"
)

// DefaultDir is %ProgramData%\Splitway.
func DefaultDir() string {
	return filepath.Join(os.Getenv("ProgramData"), "Splitway")
}
