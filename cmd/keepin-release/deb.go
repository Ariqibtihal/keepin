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
// the manifest names. Its program must be one that can be started: MyGo takes
// that from the files it packs, and Windows has no such mark on them.
var probeDeb = func(app string) (string, error) {
	f, err := os.Open(app)
	if err != nil {
		return "", err
	}
	defer f.Close()
	control, starts, err := readDeb(f)
	if err != nil {
		return "", fmt.Errorf("reading the package: %w", err)
	}
	version, err := versionOfDeb(control)
	if err == nil && !starts {
		err = errors.New("its program cannot be started: build the packages on Linux")
	}
	return version, err
}

// readDeb returns the control file of a Debian package as MyGo writes it, an ar
// archive of two .tar.gz, and whether its program may be executed.
func readDeb(r io.Reader) (control string, starts bool, err error) {
	in := bufio.NewReader(r)
	magic := make([]byte, 8)
	if _, err := io.ReadFull(in, magic); err != nil || string(magic) != "!<arch>\n" {
		return "", false, errors.New("not a Debian package")
	}
	for {
		var head [60]byte
		if _, err := io.ReadFull(in, head[:]); err != nil {
			return "", false, errors.New("the package is cut short")
		}
		size, err := strconv.ParseInt(strings.TrimSpace(string(head[48:58])), 10, 64)
		if err != nil || size < 0 || string(head[58:]) != "`\n" {
			return "", false, errors.New("not a Debian package")
		}
		member := io.LimitReader(in, size)
		switch strings.TrimRight(string(head[:16]), " /") {
		case "control.tar.gz":
			h, file, err := findIn(member, "control")
			if err != nil {
				return "", false, err
			}
			b, err := io.ReadAll(io.LimitReader(file, min(h.Size, 64<<10)))
			if err != nil {
				return "", false, err
			}
			control = string(b)
		case "data.tar.gz": // the last of them
			h, _, err := findIn(member, "opt/"+linuxPackage+"/"+linuxPackage)
			if err != nil {
				return "", false, err
			}
			return control, h.Mode&0o111 != 0, nil
		}
		if _, err := io.Copy(io.Discard, member); err != nil {
			return "", false, err
		}
		if size%2 == 1 {
			in.Discard(1)
		}
	}
}

// findIn goes to a file of a .tar.gz.
func findIn(r io.Reader, name string) (*tar.Header, io.Reader, error) {
	z, err := gzip.NewReader(r)
	if err != nil {
		return nil, nil, err
	}
	files := tar.NewReader(z)
	for {
		h, err := files.Next()
		if err != nil {
			return nil, nil, fmt.Errorf("no %s in it", name)
		}
		if strings.TrimPrefix(h.Name, "./") == name {
			return h, files, nil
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
