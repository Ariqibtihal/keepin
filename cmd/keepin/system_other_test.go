//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"testing"

	"keepin.my.id/desktop/internal/hostexec"
)

// What is not a saved media file or a web address never reaches the desktop,
// which would start a program: these return before it is asked.
func TestOnlyMediaAndWebAddressesAreOpened(t *testing.T) {
	script := filepath.Join(t.TempDir(), "run.desktop")
	if err := os.WriteFile(script, []byte("[Desktop Entry]\nExec=true\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{script, "/bin/sh", filepath.Join(t.TempDir(), "gone.mp4")} {
		if play(p) == nil {
			t.Errorf("played %q", p)
		}
	}
	for _, u := range []string{"file:///bin/sh", "http://example.invalid/", script, "javascript:1"} {
		if openURL(u) == nil {
			t.Errorf("opened %q", u)
		}
	}
	if reveal(filepath.Join(t.TempDir(), "gone")) == nil {
		t.Error("revealed what is not there")
	}
	if drawer(nil, hostexec.Runner{}) != nil {
		t.Error("draws without FFmpeg")
	}
}

// A title from a site is text in a notification, whatever is in it.
func TestNoticeBodyIsNoMarkup(t *testing.T) {
	if got := noticeBody(`Tom & <a href="https://example.invalid">Jerry</a>`); got != `Tom &amp; &lt;a href="https://example.invalid"&gt;Jerry&lt;/a&gt;` {
		t.Errorf("%q", got)
	}
}
