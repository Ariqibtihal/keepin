package main

import (
	"testing"
	"time"

	"keepin.my.id/desktop/internal/clip"
)

func TestPartOf(t *testing.T) {
	const s = time.Second
	for _, c := range []struct {
		from, to string
		want     clip.Range
		ok       bool
	}{
		{"", "", clip.Range{}, true},
		{"1:20", "2:05", clip.Range{From: 80 * s, To: 125 * s}, true},
		{"80", "", clip.Range{From: 80 * s, To: 600 * s}, true},
		{"", "0:30", clip.Range{To: 30 * s}, true},
		{"2:05", "1:20", clip.Range{}, false},
		{"soon", "", clip.Range{}, false},
	} {
		if got, err := partOf(c.from, c.to, 600*s); got != c.want || (err == nil) != c.ok {
			t.Errorf("--from %q --to %q: %v, %v", c.from, c.to, got, err)
		}
	}
}
