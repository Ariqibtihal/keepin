//go:build !windows && (!linux || android)

package hostfs

import (
	"os"
	"path/filepath"
)

// DownloadsDir returns ~/Downloads. Keepin ships for Windows and Linux;
// Android stores through its own part.
func DownloadsDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Downloads"), nil
}

// DataDir returns the user's data folder for Keepin.
func DataDir() (string, error) {
	p, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(p, "Keepin"), nil
}
