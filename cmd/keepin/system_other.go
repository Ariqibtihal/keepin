//go:build !windows

package main

import (
	"os"
	"strings"

	"github.com/egoist/mygo"

	"keepin.my.id/desktop/internal/components"
	"keepin.my.id/desktop/internal/hostfs"
	"keepin.my.id/desktop/internal/pictures"
	"keepin.my.id/desktop/internal/tool"
	"keepin.my.id/desktop/internal/update"
)

// product is the name Linux's manifests are signed for (update.Config).
const product = update.Linux

// replacesItself: the program belongs to the system's package manager, or to
// the script that installed it. Keepin only tells of a new version.
const replacesItself = false

// reveal shows path in the file manager, or opens the folder path is.
func reveal(path string) error {
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	if st.IsDir() {
		return mygo.Shell.OpenPath(path)
	}
	mygo.Shell.ShowItemInFolder(path)
	return nil
}

// play opens a finished media file in the user's player for it.
func play(path string) error {
	if err := hostfs.MediaFile(path); err != nil {
		return err
	}
	return mygo.Shell.OpenPath(path)
}

// openURL opens an HTTPS address in the user's browser; nothing else.
func openURL(u string) error {
	if err := hostfs.WebAddress(u); err != nil {
		return err
	}
	return mygo.Shell.OpenExternal(u)
}

// noticeBody is a notification's text as the system takes it: Linux's desktops
// read markup in it, links and pictures too, and it may hold a site's title.
func noticeBody(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

// drawer draws a saved video with FFmpeg, once the user has installed it:
// Linux has no picture of its own for every desktop.
func drawer(comps *components.Manager, runner tool.Runner) pictures.Draw {
	if comps == nil || !comps.Status(components.FFmpeg).Usable() {
		return nil
	}
	return frames{comps, runner}.draw
}
