package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A change goes in once, and one that no longer fits says so: a build without
// it would bring its bug back unseen.
func TestChange(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.go")
	write := func(s string) {
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c := change{"a.go", "one\ntwo\n", "three\n"}
	write("zero\r\none\r\ntwo\r\n")
	if err := c.apply(dir); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != "zero\nthree\n" {
		t.Errorf("the file holds %q", b)
	}
	for _, s := range []string{"zero\n", "one\ntwo\none\ntwo\n"} {
		write(s)
		if err := c.apply(dir); err == nil || !strings.Contains(err.Error(), "not once") {
			t.Errorf("%q: %v", s, err)
		}
	}
}
