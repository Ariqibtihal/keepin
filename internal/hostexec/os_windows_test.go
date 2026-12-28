package hostexec

import (
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// needed is a variable no tool runs well without.
const needed = "SystemRoot"

// alive reports whether a process still runs.
func alive(pid int) bool {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	ev, _ := windows.WaitForSingleObject(h, 0)
	return ev == uint32(windows.WAIT_TIMEOUT)
}

func TestPathIsWindowsOwn(t *testing.T) {
	if p := systemPath(); strings.Count(p, ";") != 1 {
		t.Errorf("PATH = %q, want Windows' two folders", p)
	}
}
