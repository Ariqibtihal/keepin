package hostfs

import "testing"

// Nothing but a web address reaches the Shell, which would start a program.
func TestOpenURLRefusesTheRest(t *testing.T) {
	for _, u := range []string{"file:///C:/Windows/System32/calc.exe", `C:\Windows\notepad.exe`, "http://github.com/"} {
		if err := OpenURL(u); err == nil {
			t.Errorf("opened %q", u)
		}
	}
}
