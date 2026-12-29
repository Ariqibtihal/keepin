package components

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"keepin.my.id/desktop/internal/apperr"
)

// storedXZ is content as an .xz file without a check that leaves it unpacked,
// which is all this test needs of the format (internal/xz has the rest).
func storedXZ(content []byte) []byte {
	le := binary.LittleEndian
	sealed := func(b []byte) []byte { return le.AppendUint32(b, crc32.ChecksumIEEE(b)) }
	number := func(b []byte, v int) []byte { return binary.AppendUvarint(b, uint64(v)) }
	pad := func(b []byte) []byte { return append(b, make([]byte, -len(b)&3)...) }

	out := []byte{0xFD, '7', 'z', 'X', 'Z', 0}
	flags := []byte{0, 0}
	out = append(append(out, flags...), le.AppendUint32(nil, crc32.ChecksumIEEE(flags))...)
	block := sealed([]byte{2, 0, 0x21, 1, 0, 0, 0, 0})
	for control, rest := byte(1), content; len(rest) > 0; control = 2 {
		n := min(len(rest), 1<<16)
		block = append(block, control, byte((n-1)>>8), byte(n-1))
		block = append(block, rest[:n]...)
		rest = rest[n:]
	}
	block = append(block, 0)
	index := sealed(pad(number(number([]byte{0, 1}, len(block)), len(content))))
	out = append(append(out, pad(block)...), index...)
	end := append(le.AppendUint32(nil, uint32(len(index)/4-1)), flags...)
	out = le.AppendUint32(out, crc32.ChecksumIEEE(end))
	return append(append(out, end...), 'Y', 'Z')
}

type tarEntry struct {
	name, body string
	link       bool
}

func tarXZOf(t *testing.T, entries ...tarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Mode: 0o644, Size: int64(len(e.body)), Typeflag: tar.TypeReg}
		switch {
		case e.link:
			h.Typeflag, h.Linkname = tar.TypeSymlink, "/bin/sh"
		case strings.HasSuffix(e.name, "/"):
			h.Typeflag = tar.TypeDir
		}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(e.body))
	}
	w.Close()
	return storedXZ(buf.Bytes())
}

// linuxFFmpeg publishes archive as FFmpeg's builds for Linux come.
func linuxFFmpeg(p *publisher, archive []byte) Release {
	r := p.zipRelease(archive, []File{{"ff/bin/ffmpeg", "ffmpeg"}, {"ff/LICENSE.txt", "LICENSE.txt"}}, "ffmpeg", "libmp3lame")
	r.OS, r.Arch, r.Archive = "linux", "amd64", tarXZ
	return r
}

// A tar.xz gives the listed files alone, and the program may run.
func TestTarXZKeepsOnlyListedFiles(t *testing.T) {
	e := newEnv(t)
	program := "ffmpeg version 9.1 libmp3lame" + strings.Repeat("x", 200_000)
	rel := linuxFFmpeg(e.pub, tarXZOf(t, tarEntry{name: "ff/"}, tarEntry{name: "ff/LICENSE.txt", body: "LGPL"},
		tarEntry{name: "ff/bin/ffmpeg", body: program}, tarEntry{name: "ff/bin/ffplay", body: "not wanted"}))
	m := e.manager(t, rel)
	m.Install(FFmpeg)
	s := settle(t, m, FFmpeg)
	if s.Phase != Ready || len(s.Installed.Files) != 2 || s.Installed.Size != int64(len(program)+4) {
		t.Fatalf("%v %v %+v", s, s.Err, s.Installed)
	}
	l, err := m.Acquire(FFmpeg)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	if b, _ := os.ReadFile(l.Exe); string(b) != program {
		t.Errorf("%d bytes of %d", len(b), len(program))
	}
	if st, err := os.Stat(l.Exe); err != nil || runtime.GOOS != "windows" && st.Mode().Perm() != 0o755 {
		t.Errorf("mode %v, %v", st.Mode(), err)
	}
	if entries, _ := os.ReadDir(l.Dir); len(entries) != 2 {
		t.Errorf("%d files in its folder", len(entries))
	}
}

// A plain executable may run too: a download is no program on Linux.
func TestPlainExecutableMayRun(t *testing.T) {
	e := newEnv(t)
	m := e.manager(t, e.pub.exeRelease("1", []byte("tool 1")))
	m.Install(YtDlp)
	settle(t, m, YtDlp)
	l, err := m.Acquire(YtDlp)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	if st, err := os.Stat(l.Exe); err != nil || runtime.GOOS != "windows" && st.Mode().Perm() != 0o755 {
		t.Errorf("mode %v, %v", st.Mode(), err)
	}
}

// What a tar.xz must not do is refused, and leaves nothing behind.
func TestTarXZRefusals(t *testing.T) {
	good := []tarEntry{{name: "ff/LICENSE.txt", body: "LGPL"}, {name: "ff/bin/ffmpeg", body: "ffmpeg libmp3lame"}}
	whole := tarXZOf(t, good...)
	for what, archive := range map[string][]byte{
		"a name that escapes": tarXZOf(t, append([]tarEntry{{name: "../evil", body: "x"}}, good...)...),
		"an absolute name":    tarXZOf(t, append([]tarEntry{{name: "/etc/evil", body: "x"}}, good...)...),
		"a link":              tarXZOf(t, good[0], tarEntry{name: "ff/bin/ffmpeg", link: true}),
		"a file missing":      tarXZOf(t, good[0]),
		"a file twice":        tarXZOf(t, good[0], good[0], good[1]),
		"not an xz":           []byte("not an xz file at all"),
		"cut":                 whole[:len(whole)/4],
	} {
		e := newEnv(t)
		m := e.manager(t, linuxFFmpeg(e.pub, archive))
		m.Install(FFmpeg)
		if s := settle(t, m, FFmpeg); s.Phase != Absent || !apperr.Is(s.Err, apperr.ToolIntegrity) {
			t.Errorf("%s: %v %v", what, s, s.Err)
		}
		for _, d := range []string{"staging", "bin"} {
			_ = filepath.WalkDir(filepath.Join(e.dir, d), func(p string, f os.DirEntry, err error) error {
				if err == nil && !f.IsDir() {
					t.Errorf("%s left %s", what, p)
				}
				return nil
			})
		}
	}
}

// Closing Keepin does not wait for an archive to be unpacked.
func TestUnpackingStops(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "a.tar.xz")
	os.WriteFile(archive, tarXZOf(t, tarEntry{name: "a", body: "a"}), 0o600)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := extract(ctx, archive, tarXZ, []File{{"a", "a"}}, t.TempDir(), 1<<20, nil, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "canceled") {
		t.Errorf("%v", err)
	}
}
