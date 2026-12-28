package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// deb writes a Debian package the way MyGo does: a member of odd length is
// padded.
func deb(t *testing.T, control string, mode int64) string {
	t.Helper()
	tgz := func(files ...[2]string) string {
		var b bytes.Buffer
		z := gzip.NewWriter(&b)
		w := tar.NewWriter(z)
		for _, f := range files {
			if err := w.WriteHeader(&tar.Header{Name: f[0], Mode: mode, Size: int64(len(f[1]))}); err != nil {
				t.Fatal(err)
			}
			w.Write([]byte(f[1]))
		}
		if err := errors.Join(w.Close(), z.Close()); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	var b bytes.Buffer
	b.WriteString("!<arch>\n")
	for _, m := range [][2]string{{"debian-binary", "2.0\n"}, {"odd", "123"},
		{"control.tar.gz", tgz([2]string{"./md5sums", "x"}, [2]string{"./control", control})},
		{"data.tar.gz", tgz([2]string{"./opt/keepin/LICENSE-MIT", "x"}, [2]string{"./opt/keepin/keepin", "ELF"})}} {
		fmt.Fprintf(&b, "%-16s%-12d%-6d%-6d%-8s%-10d`\n%s", m[0], 0, 0, 0, "100644", len(m[1]), m[1])
		if len(m[1])%2 == 1 {
			b.WriteByte('\n')
		}
	}
	p := filepath.Join(t.TempDir(), "keepin.deb")
	if err := os.WriteFile(p, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

const ourControl = "Package: keepin\nVersion: 0.6.0~beta.1\nArchitecture: amd64\nMaintainer: x\nDescription: a\n Version: 9.9.9\n"

func TestProbeDeb(t *testing.T) {
	if v, err := probeDeb(deb(t, ourControl, 0o755)); v != "0.6.0-beta.1" || err != nil {
		t.Errorf("%q, %v", v, err)
	}
	if v, err := probeDeb(deb(t, strings.Replace(ourControl, "~beta.1", "", 1), 0o755)); v != "0.6.0" || err != nil {
		t.Errorf("%q, %v", v, err)
	}
	for _, change := range [][2]string{{"keepin", "other"}, {"amd64", "arm64"}, {"Version: 0.6.0~beta.1\n", ""}} {
		if v, err := probeDeb(deb(t, strings.Replace(ourControl, change[0], change[1], 1), 0o755)); err == nil {
			t.Errorf("%v gives %q", change, v)
		}
	}
	// As packed on Windows: installed, it would not start.
	if v, err := probeDeb(deb(t, ourControl, 0o644)); err == nil || !strings.Contains(err.Error(), "on Linux") {
		t.Errorf("a program that cannot be executed gives %q, %v", v, err)
	}
	whole, err := os.ReadFile(deb(t, ourControl, 0o755))
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{0, 7, 30, 100, 300, 460, len(whole) - 200} {
		p := filepath.Join(t.TempDir(), "cut.deb")
		os.WriteFile(p, whole[:n], 0o600)
		if v, err := probeDeb(p); err == nil {
			t.Errorf("cut at %d gives %q", n, v)
		}
	}
}

// A Linux package is signed for Linux's channels after its version was read
// from it, and is verified as no other product's.
func TestSignADeb(t *testing.T) {
	dir := t.TempDir()
	k, err := keygen(filepath.Join(dir, "keys"))
	if err != nil {
		t.Fatal(err)
	}
	was := probe
	defer func() { probe = was }()
	probe = func(string) (string, error) { return "", errors.New("a package does not run here") }
	app, out := deb(t, ourControl, 0o755), filepath.Join(dir, "linux-beta.json")
	args := func(version string) []string {
		return []string{"sign", "-channel", "linux-beta", "-key", k.Private, "-app", app, "-version", version, "-url", "https://example.invalid/k.deb", "-out", out}
	}
	var said bytes.Buffer
	if err := run(args("0.6.0-beta.2"), &said, time.Now); err == nil || !strings.Contains(err.Error(), "0.6.0-beta.1") {
		t.Fatalf("another version than the package's: %v", err)
	}
	if err := run(args("0.6.0-beta.1"), &said, time.Now); err != nil {
		t.Fatal(err)
	}
	for ch, ok := range map[string]bool{"linux-beta": true, "linux-stable": false, "beta": false, "android-beta": false} {
		err := run([]string{"verify", "-channel", ch, "-manifest", out, "-keys", k.Public, "-app", app}, &said, time.Now)
		if (err == nil) != ok {
			t.Errorf("as %s: %v", ch, err)
		}
	}
}
