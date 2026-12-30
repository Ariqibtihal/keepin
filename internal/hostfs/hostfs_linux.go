//go:build !android

package hostfs

import (
	"os"
	"path/filepath"
	"strings"
)

// DownloadsDir returns the user's Downloads folder as the desktop knows it
// (XDG user directories), also under another name or moved, else
// ~/Downloads.
func DownloadsDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	config, err := baseDir("XDG_CONFIG_HOME", ".config")
	if err != nil {
		return "", err
	}
	if b, err := os.ReadFile(filepath.Join(config, "user-dirs.dirs")); err == nil {
		if dir := userDir(string(b), "XDG_DOWNLOAD_DIR", home); dir != "" {
			return dir, nil
		}
	}
	return filepath.Join(home, "Downloads"), nil
}

// DataDir returns ~/.local/share/keepin, or where XDG_DATA_HOME says, where
// settings, the queue and the history live, never beside the program.
func DataDir() (string, error) {
	p, err := baseDir("XDG_DATA_HOME", ".local/share")
	if err != nil {
		return "", err
	}
	return filepath.Join(p, "keepin"), nil
}

// baseDir returns an XDG base directory. A relative one is not valid and is
// passed over (XDG Base Directory Specification).
func baseDir(name, usual string) (string, error) {
	if p := os.Getenv(name); filepath.IsAbs(p) {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, usual), nil
}

// userDir reads one folder of user-dirs.dirs, whose lines are
// NAME="$HOME/folder" or NAME="/folder", with a backslash before a special
// character. It returns "" when the file has none, or names the home folder
// itself, which says there is no such folder.
func userDir(file, name, home string) string {
	dir := ""
	for line := range strings.Lines(file) {
		v, ok := strings.CutPrefix(strings.TrimSpace(line), name)
		if !ok {
			continue
		}
		if v, ok = strings.CutPrefix(strings.TrimSpace(v), "="); !ok {
			continue
		}
		v = strings.TrimSpace(v)
		if len(v) < 2 || v[0] != '"' || v[len(v)-1] != '"' {
			continue
		}
		v = v[1 : len(v)-1]
		at := ""
		if rest, ok := strings.CutPrefix(v, "$HOME"); ok && (rest == "" || rest[0] == '/') {
			at, v = home, rest
		} else if !strings.HasPrefix(v, "/") {
			continue
		}
		var b strings.Builder
		for i := 0; i < len(v); i++ {
			if v[i] == '\\' && i+1 < len(v) {
				i++
			}
			b.WriteByte(v[i])
		}
		dir = filepath.Join(at, b.String()) // the last one counts
	}
	if dir == filepath.Clean(home) {
		return ""
	}
	return dir
}
