// Package clip describes a part of a media: from when to when, as the user
// writes it and as a file's name carries it, and the runs of bytes of a
// source that hold it. It never touches the network or a file.
package clip

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Range is the part from From to To on the media's timeline. The zero Range
// is the whole media.
type Range struct {
	From time.Duration `json:"from"`
	To   time.Duration `json:"to"`
}

// Set reports a real part: anything else stands for the whole media.
func (r Range) Set() bool { return r.From >= 0 && r.To > r.From }

// Length is how long the part is.
func (r Range) Length() time.Duration {
	if !r.Set() {
		return 0
	}
	return r.To - r.From
}

// Clean is r, or the zero Range for one that is no part, as a file edited by
// hand can hold.
func (r Range) Clean() Range {
	if !r.Set() {
		return Range{}
	}
	return r
}

// String writes the part for people: "1:20–2:05", "" for the whole.
func (r Range) String() string {
	if !r.Set() {
		return ""
	}
	return Clock(r.From) + "–" + Clock(r.To)
}

// Suffix is what a file's name says of the part: " (1.20-2.05)", without the
// colons Windows forbids; "" for the whole.
func (r Range) Suffix() string {
	if !r.Set() {
		return ""
	}
	plain := func(d time.Duration) string {
		return strings.ReplaceAll(strings.ReplaceAll(Clock(d), ".", ","), ":", ".")
	}
	return " (" + plain(r.From) + "-" + plain(r.To) + ")"
}

// Clock writes a time as Parse reads it: "1:20", "1:02:03", "0:05.5".
func Clock(d time.Duration) string {
	ms := max(d, 0).Round(time.Millisecond).Milliseconds()
	sec, ms := ms/1000, ms%1000
	var out string
	if sec >= 3600 {
		out = fmt.Sprintf("%d:%02d:%02d", sec/3600, sec/60%60, sec%60)
	} else {
		out = fmt.Sprintf("%d:%02d", sec/60, sec%60)
	}
	if ms > 0 {
		out += "." + strings.TrimRight(fmt.Sprintf("%03d", ms), "0")
	}
	return out
}

// longest is the latest time Parse takes: no media is as long.
const longest = 1000 * time.Hour

var (
	// A number pad has no colon, and Indonesian writes 1.20 for it: two
	// digits after a point are the next part of a clock, one or three the
	// fraction of a second.
	clock    = regexp.MustCompile(`^(\d{1,7})(?::(\d{1,2}))?(?::(\d{1,2}))?(?:[.,](\d{1,3}))?$`)
	pointed  = regexp.MustCompile(`^\d{1,7}(?:[.,]\d{2}){1,2}$`)
	fraction = regexp.MustCompile(`^(\d{1,7})[.,](\d|\d{3})$`)
	units    = regexp.MustCompile(`^(?:(\d{1,4})h)?(?:(\d{1,6})m)?(?:(\d{1,7})s)?$`)
)

// plain writes the digits and marks that Chinese and Hindi keyboards give as
// those the patterns know: "1：20" as "1:20".
func plain(r rune) rune {
	switch {
	case r >= '０' && r <= '９':
		return r - '０' + '0'
	case r >= '०' && r <= '९':
		return r - '०' + '0'
	case r == '：':
		return ':'
	case r == '。', r == '．':
		return '.'
	case r == '，':
		return ','
	}
	return r
}

// Parse reads a time as people write it: seconds ("80", "80.5"), a clock
// ("1:20", "01:02:03", "1:20.5"), and as YouTube's links do ("1m20s").
func Parse(text string) (time.Duration, bool) {
	text = strings.ToLower(strings.TrimSpace(strings.Map(plain, text)))
	if m := fraction.FindStringSubmatch(text); m != nil {
		return from("", "", m[1], m[2])
	}
	if pointed.MatchString(text) {
		text = strings.NewReplacer(".", ":", ",", ":").Replace(text)
	}
	if m := clock.FindStringSubmatch(text); m != nil {
		switch {
		case m[3] != "":
			return from(m[1], m[2], m[3], m[4])
		case m[2] != "":
			return from("", m[1], m[2], m[4])
		}
		return from("", "", m[1], m[4])
	}
	if m := units.FindStringSubmatch(text); m != nil && text != "" {
		h, _ := strconv.Atoi("0" + m[1])
		min, _ := strconv.Atoi("0" + m[2])
		sec, _ := strconv.Atoi("0" + m[3])
		return within(time.Duration(h)*time.Hour + time.Duration(min)*time.Minute + time.Duration(sec)*time.Second)
	}
	return 0, false
}

// from adds up the parts of a clock. A part after another stays under 60.
func from(h, m, s, frac string) (time.Duration, bool) {
	hours, _ := strconv.Atoi("0" + h)
	minutes, _ := strconv.Atoi("0" + m)
	seconds, _ := strconv.Atoi("0" + s)
	if h != "" && minutes > 59 || (h != "" || m != "") && seconds > 59 {
		return 0, false
	}
	ms := 0
	if frac != "" {
		ms, _ = strconv.Atoi((frac + "00")[:3])
	}
	return within(time.Duration(hours)*time.Hour + time.Duration(minutes)*time.Minute +
		time.Duration(seconds)*time.Second + time.Duration(ms)*time.Millisecond)
}

func within(d time.Duration) (time.Duration, bool) {
	if d > longest {
		return 0, false
	}
	return d, true
}

// Span is a run of bytes of a source.
type Span struct {
	Off int64 `json:"off"`
	Len int64 `json:"len"`
}

// Sum is how many bytes spans hold.
func Sum(spans []Span) (n int64) {
	for _, s := range spans {
		n += s.Len
	}
	return n
}

// Local is where the bytes [off, off+n) of the source stand in a file that
// holds spans one after another, false when it does not hold all of them.
func Local(spans []Span, off, n int64) (int64, bool) {
	at := int64(0)
	for _, s := range spans {
		if off >= s.Off && off+n <= s.Off+s.Len {
			return at + off - s.Off, true
		}
		at += s.Len
	}
	return 0, false
}

// Piece is what a source must give for a part of its media.
type Piece struct {
	// Spans are the bytes needed, in the order they are saved. Head is the
	// start of them, read to find the others.
	Spans []Span
	Head  []byte
	// Start is where on the media's timeline the saved picture begins: the
	// key frame before the part, which the sound starts with too.
	Start time.Duration
	// Video and Audio are where the source's tracks end, 0 when it does not
	// tell or has none.
	Video, Audio time.Duration
}
