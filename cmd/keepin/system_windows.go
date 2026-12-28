package main

import (
	"keepin.my.id/desktop/internal/components"
	"keepin.my.id/desktop/internal/hostfs"
	"keepin.my.id/desktop/internal/pictures"
	"keepin.my.id/desktop/internal/tool"
)

// product is the name Windows' manifests are signed for (update.Config).
const product = ""

// replacesItself: Keepin for Windows is one EXE, which puts a new version of
// itself in its own place.
const replacesItself = true

func reveal(path string) error { return hostfs.Reveal(path) }
func play(path string) error   { return hostfs.Play(path) }
func openURL(u string) error   { return hostfs.OpenURL(u) }

// drawer has the Shell draw a saved video.
func drawer(*components.Manager, tool.Runner) pictures.Draw { return hostfs.Thumbnail }
