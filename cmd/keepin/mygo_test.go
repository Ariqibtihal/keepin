package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"keepin.my.id/desktop/internal/i18n"
)

// The packages for Linux (cmd/keepin/mygo.json) are of the same release as
// the APK (mygo.json), and name files that are here.
func TestLinuxPackagesFollowTheRelease(t *testing.T) {
	type config struct {
		Name, Slug, Identifier, Version, License, Icon string
		Resources                                      []string
		Linux                                          struct {
			Comment, Command string
			WebView          *bool
		}
	}
	read := func(path string) (c config) {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, &c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	linux, android := read("mygo.json"), read(filepath.Join("..", "..", "mygo.json"))
	if linux.Version != android.Version || linux.Name != android.Name {
		t.Errorf("Linux is %s %s, Android %s %s", linux.Name, linux.Version, android.Name, android.Version)
	}
	if linux.Identifier == android.Identifier {
		t.Error("both have one identifier")
	}
	// keepin-release and the files installed go by the name.
	if linux.Slug != "keepin" || linux.Linux.Command != "keepin" || linux.License != "MIT OR GPL-3.0-only" {
		t.Errorf("%+v", linux)
	}
	if linux.Linux.WebView == nil || *linux.Linux.WebView {
		t.Error("the packages would ask for WebKitGTK, which Keepin never loads")
	}
	for _, f := range append([]string{linux.Icon}, linux.Resources...) {
		if _, err := os.Stat(filepath.FromSlash(f)); err != nil {
			t.Error(err)
		}
	}
}

// The menus of Linux say what Keepin does in each of its languages, from the
// catalogs that MyGo packages.
func TestLinuxMenuSpeaksEveryLanguage(t *testing.T) {
	seen := map[string]bool{}
	for _, l := range i18n.Languages() {
		b, err := os.ReadFile(filepath.Join("locales", string(l.Lang)+".json"))
		if err != nil {
			t.Error(err)
			continue
		}
		var c map[string]string
		if err := json.Unmarshal(b, &c); err != nil {
			t.Errorf("%s: %v", l.Lang, err)
		}
		if says := c["mygo.appDescription"]; says == "" || seen[says] {
			t.Errorf("%s says %q", l.Lang, says)
		} else {
			seen[says] = true
		}
	}
	var app struct {
		Linux struct{ Comment string }
	}
	if b, err := os.ReadFile("mygo.json"); err != nil || json.Unmarshal(b, &app) != nil || !seen[app.Linux.Comment] {
		t.Errorf("the entry itself says %q, %v", app.Linux.Comment, err)
	}
}
