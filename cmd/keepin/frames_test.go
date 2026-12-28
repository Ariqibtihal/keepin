package main

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"keepin.my.id/desktop/internal/apperr"
	"keepin.my.id/desktop/internal/components"
	"keepin.my.id/desktop/internal/hostexec"
	"keepin.my.id/desktop/internal/tool"
)

type fakeFFmpeg struct {
	missing bool
	// at gives what is written for a start; nothing is written past the end.
	at    map[string][]byte
	err   error
	block chan struct{}
	runs  []tool.Command
}

func (f *fakeFFmpeg) Acquire(n components.Name) (*components.Lease, error) {
	if f.missing || n != components.FFmpeg {
		return nil, apperr.NeedTool(string(n), "not installed")
	}
	return &components.Lease{Exe: "/data/ffmpeg"}, nil
}

func (f *fakeFFmpeg) Run(_ context.Context, c tool.Command) error {
	if f.block != nil {
		<-f.block
	}
	f.runs = append(f.runs, c)
	c.Stdout.Write(f.at[c.Args[slices.Index(c.Args, "-ss")+1]])
	return f.err
}

func aPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestFrames(t *testing.T) {
	clip := filepath.Join(t.TempDir(), "-klip: é.mp4")
	if os.WriteFile(clip, nil, 0o600) != nil { // a colon is no name on Windows
		clip = filepath.Join(t.TempDir(), "-klip é.mp4")
		if err := os.WriteFile(clip, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name string
		f    *fakeFFmpeg
		runs int
		ok   bool
	}{
		{"a second in", &fakeFFmpeg{at: map[string][]byte{"1": aPNG(t, 180, 320)}}, 1, true},
		{"shorter than a second", &fakeFFmpeg{at: map[string][]byte{"0": aPNG(t, 180, 320)}}, 2, true},
		{"no video", &fakeFFmpeg{}, 2, false},
		{"refused", &fakeFFmpeg{err: &tool.ExitError{Code: 1}}, 1, false},
		{"larger than asked", &fakeFFmpeg{at: map[string][]byte{"1": aPNG(t, 180, 321)}}, 1, false},
		{"not a picture", &fakeFFmpeg{at: map[string][]byte{"1": []byte("x")}}, 1, false},
		{"not installed", &fakeFFmpeg{missing: true}, 0, false},
	} {
		img, err := frames{c.f, c.f}.draw(t.Context(), clip, 320)
		if (err == nil && img != nil) != c.ok || len(c.f.runs) != c.runs {
			t.Errorf("%s: %v after %d runs", c.name, err, len(c.f.runs))
		}
		for _, r := range c.f.runs {
			// The name is one argument that no protocol nor option can be.
			if i := slices.Index(r.Args, "-i"); r.Args[i+1] != "file:"+clip || !strings.Contains(strings.Join(r.Args[:i], " "), "-protocol_whitelist file") {
				t.Errorf("%s: %q", c.name, r.Args)
			}
		}
	}
	f := &fakeFFmpeg{}
	if _, err := (frames{f, f}).draw(t.Context(), filepath.Join(t.TempDir(), "gone.mp4"), 320); err == nil || len(f.runs) != 0 {
		t.Errorf("a file that is gone: %v, %d runs", err, len(f.runs))
	}
}

// A drive that does not answer holds nobody up.
func TestFramesReturnAtTheEnd(t *testing.T) {
	clip := filepath.Join(t.TempDir(), "a.mp4")
	if err := os.WriteFile(clip, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f := &fakeFFmpeg{block: make(chan struct{})}
	defer close(f.block)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := (frames{f, f}).draw(ctx, clip, 320); !errors.Is(err, context.Canceled) {
		t.Errorf("%v", err)
	}
}

// With a real FFmpeg, where the computer has one, as CI's Linux does.
func TestFramesWithFFmpeg(t *testing.T) {
	exe, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg here")
	}
	for _, length := range []string{"2", "0.4"} {
		clip := filepath.Join(t.TempDir(), "klip é, 100%.mp4")
		if out, err := exec.Command(exe, "-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=s=720x1280:r=25:d="+length,
			"-pix_fmt", "yuv420p", "-c:v", "mpeg4", clip).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		img, err := frames{installed(exe), hostexec.Runner{}}.draw(t.Context(), clip, 320)
		if err != nil {
			t.Fatalf("%s s: %v", length, err)
		}
		if b := img.Bounds(); b.Dx() != 180 || b.Dy() != 320 {
			t.Errorf("%s s: a picture of %v", length, b)
		}
	}
}

// installed is the component manager with FFmpeg at this path.
type installed string

func (e installed) Acquire(components.Name) (*components.Lease, error) {
	return &components.Lease{Exe: string(e)}, nil
}
