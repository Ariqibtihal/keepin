//go:build !windows

package main

// fitWindow: MyGo fits the window to the displays.
var fitWindow = sizeWindow

// maximizedAt is only needed on Windows: elsewhere MyGo tells it all.
func maximizedAt(uintptr) (maximizedPlace, bool) { return maximizedPlace{}, false }
