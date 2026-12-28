package main

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

// linuxPackage is the slug in cmd/keepin/mygo.json.
const linuxPackage = "keepin"

// probeDeb reads the version of a Debian package, which this computer cannot
// run, from its control file. It must be Keepin's own, for amd64: the one
// the manifest names.
var probeDeb = func(app string) (string, error) {
	f, err := os.Open(app)
	if err != nil {
		return "", err
	}
	defer f.Close()
	control, err := debControl(f)
	if err != nil {
		return "", fmt.Errorf("reading the package: %w", err)
	}
	return versionOfDeb(control)
}

// debControl returns the control file of a Debian package as MyGo writes it:
// an ar archive whose control.tar.gz holds it.
func debControl(r io.Reader) (string, error) {
	in := bufio.NewReader(r)
	magic := make([]byte, 8)
	if _, err := io.ReadFull(in, magic); err != nil || string(magic) != "!<arch>\n" {
		return "", errors.New("not a Debian package")
	}
	for {
		var head [60]byte
		if _, err := io.ReadFull(in, head[:]); err != nil {
			return "", errors.New("no control.tar.gz")
		}
		size, err := strconv.ParseInt(strings.TrimSpace(string(head[48:58])), 10, 64)
		if err != nil || size < 0 || string(head[58:]) != "`\n" {
			return "", errors.New("not a Debian package")
		}
		if strings.TrimRight(string(head[:16]), " /") == "control.tar.gz" {
			return controlIn(io.LimitReader(in, size))
		}
		if _, err := io.CopyN(io.Discard, in, size+size%2); err != nil {
			return "", errors.New("the package is cut short")
		}
	}
}

func controlIn(r io.Reader) (string, error) {
	z, err := gzip.NewReader(r)
	if err != nil {
		return "", err
	}
	files := tar.NewReader(z)
	for {
		h, err := files.Next()
		if err != nil {
			return "", errors.New("no control file")
		}
		if strings.TrimPrefix(h.Name, "./") == "control" {
			b, err := io.ReadAll(io.LimitReader(files, 64<<10))
			return string(b), err
		}
	}
}

// versionOfDeb gives the release version back: Debian writes the pre-release
// 0.6.0-beta.1 as 0.6.0~beta.1.
func versionOfDeb(control string) (string, error) {
	field := map[string]string{}
	for line := range strings.Lines(control) {
		if name, v, ok := strings.Cut(line, ":"); ok && !strings.HasPrefix(line, " ") {
			field[name] = strings.TrimSpace(v)
		}
	}
	if field["Package"] != linuxPackage || field["Architecture"] != "amd64" || field["Version"] == "" {
		return "", errors.New("not Keepin's package for amd64")
	}
	return strings.Replace(field["Version"], "~", "-", 1), nil
}
