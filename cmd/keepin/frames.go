package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"strconv"

	"keepin.my.id/desktop/internal/components"
	"keepin.my.id/desktop/internal/hostfs"
	"keepin.my.id/desktop/internal/tool"
)

// maxFrame bounds the PNG of a small picture.
const maxFrame = 4 << 20

// frames draws the pictures of saved videos with FFmpeg.
type frames struct {
	tools interface {
		Acquire(components.Name) (*components.Lease, error)
	}
	runner tool.Runner
}

// draw makes a picture of the video at path, no longer than side: its frame a
// second in, as many begin black, or the first of a shorter one. When ctx
// ends first it returns and leaves behind whoever waits for a drive that does
// not answer (pictures.Draw).
func (f frames) draw(ctx context.Context, path string, side int) (image.Image, error) {
	type answer struct {
		img image.Image
		err error
	}
	got := make(chan answer, 1)
	go func() {
		img, err := f.frame(ctx, path, side)
		got <- answer{img, err}
	}()
	select {
	case a := <-got:
		return a.img, a.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (f frames) frame(ctx context.Context, path string, side int) (image.Image, error) {
	if err := hostfs.MediaFile(path); err != nil {
		return nil, err
	}
	ffmpeg, err := f.tools.Acquire(components.FFmpeg)
	if err != nil {
		return nil, err
	}
	defer ffmpeg.Release()
	for _, at := range []string{"1", "0"} {
		out := &tool.Limited{Max: maxFrame}
		err = f.runner.Run(ctx, tool.Command{Path: ffmpeg.Exe, Args: frameArgs(path, at, side), Stdout: out})
		if err != nil {
			return nil, err
		}
		if b := out.Bytes(); len(b) > 0 {
			return smallPicture(b, side)
		}
	}
	return nil, errors.New("no frame")
}

// frameArgs has FFmpeg write one frame as a PNG to its output. Only the file
// itself is read, whatever it refers to, and nothing is made larger.
func frameArgs(path, at string, side int) []string {
	s := strconv.Itoa(side)
	return []string{"-hide_banner", "-nostdin", "-nostats", "-loglevel", "error", "-protocol_whitelist", "file",
		"-ss", at, "-i", "file:" + path, "-map", "0:v:0", "-an", "-sn", "-dn", "-frames:v", "1",
		"-vf", "scale=w='min(" + s + ",iw)':h='min(" + s + ",ih)':force_original_aspect_ratio=decrease",
		"-c:v", "png", "-f", "image2pipe", "pipe:1"}
}

// smallPicture decodes a PNG, which must be as small as was asked for.
func smallPicture(b []byte, side int) (image.Image, error) {
	c, err := png.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	if c.Width > side || c.Height > side {
		return nil, fmt.Errorf("a frame of %d by %d", c.Width, c.Height)
	}
	return png.Decode(bytes.NewReader(b))
}
