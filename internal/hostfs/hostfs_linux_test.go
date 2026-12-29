//go:build !android

package hostfs

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUserDir(t *testing.T) {
	for file, want := range map[string]string{
		`XDG_DOWNLOAD_DIR="$HOME/Unduhan"`: "/home/a/Unduhan",
		"# written by xdg-user-dirs-update\nXDG_DESKTOP_DIR=\"$HOME/Meja\"\nXDG_DOWNLOAD_DIR=\"$HOME/Загрузки/\"\n": "/home/a/Загрузки",
		`XDG_DOWNLOAD_DIR="/data/dl"`:                                    "/data/dl",
		`  XDG_DOWNLOAD_DIR = "$HOME/a \"b\" \$c"  `:                     `/home/a/a "b" $c`,
		"XDG_DOWNLOAD_DIR=\"$HOME/one\"\nXDG_DOWNLOAD_DIR=\"$HOME/two\"": "/home/a/two",
		`XDG_DOWNLOAD_DIR="$HOME/"`:                                      "", // no such folder
		`XDG_DOWNLOAD_DIR="$HOMEX/dl"`:                                   "",
		`XDG_DOWNLOAD_DIR="dl"`:                                          "",
		`XDG_DOWNLOAD_DIR=$HOME/dl`:                                      "",
		`XDG_DOWNLOAD_DIRS="$HOME/dl"`:                                   "",
		`#XDG_DOWNLOAD_DIR="$HOME/dl"`:                                   "",
		``:                                                               "",
	} {
		if got := userDir(file, "XDG_DOWNLOAD_DIR", "/home/a"); got != want {
			t.Errorf("%q: %q, want %q", file, got, want)
		}
	}
}

func TestXDGFolders(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_DATA_HOME", "relative/is/not/valid")
	check := func(what string, get func() (string, error), want string) {
		t.Helper()
		if got, err := get(); err != nil || got != want {
			t.Errorf("%s = %q, %v, want %q", what, got, err, want)
		}
	}
	check("downloads", DownloadsDir, filepath.Join(home, "Downloads"))
	check("data", DataDir, filepath.Join(home, ".local/share/keepin"))

	config := filepath.Join(home, "conf")
	if err := os.Mkdir(config, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(config, "user-dirs.dirs"), []byte("XDG_DOWNLOAD_DIR=\"$HOME/Unduhan\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	check("downloads", DownloadsDir, filepath.Join(home, "Unduhan"))
	check("data", DataDir, filepath.Join(home, "data", "keepin"))
}
