package clip

import (
	"encoding/json"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	const s = time.Second
	for text, want := range map[string]time.Duration{
		"80": 80 * s, " 0 ": 0, "1:20": 80 * s, "01:02:03": 3723 * s, "90:00": 5400 * s, "0:05": 5 * s,
		"80.5": 80*s + 500*time.Millisecond, "80,5": 80*s + 500*time.Millisecond, "1:20.25": 80*s + 250*time.Millisecond,
		"1.20": 80 * s, "1,20": 80 * s, "1.02.03": 3723 * s, "2.125": 2125 * time.Millisecond,
		"80s": 80 * s, "1m20s": 80 * s, "1h2m3s": 3723 * s, "2M": 120 * s, "1:2:3": 3723 * s,
		"1：20": 80 * s, "１：２０": 80 * s, "1。20": 80 * s, "१:२०": 80 * s,
	} {
		if got, ok := Parse(text); !ok || got != want {
			t.Errorf("Parse(%q) = %v, %v, want %v", text, got, ok, want)
		}
	}
	for _, text := range []string{"", "abc", "1:60", "1:60:00", "1:99:00", "-5", "1::2", "1:2:3:4", "9999999:00", "s", "1:20:", "12345678"} {
		if got, ok := Parse(text); ok {
			t.Errorf("Parse(%q) = %v, want none", text, got)
		}
	}
}

// What Clock writes, Parse reads back: the fields rewrite what was typed.
func TestClockReadsBack(t *testing.T) {
	for _, d := range []time.Duration{0, 5 * time.Second, 80 * time.Second, 3723 * time.Second, 80*time.Second + 500*time.Millisecond,
		80*time.Second + 250*time.Millisecond, 59*time.Second + 999*time.Millisecond, 7 * time.Millisecond, 40 * time.Hour} {
		if got, ok := Parse(Clock(d)); !ok || got != d {
			t.Errorf("Parse(Clock(%v)) = Parse(%q) = %v, %v", d, Clock(d), got, ok)
		}
	}
}

func TestRange(t *testing.T) {
	r := Range{80 * time.Second, 125 * time.Second}
	if r.String() != "1:20–2:05" || r.Suffix() != " (1.20-2.05)" || r.Length() != 45*time.Second {
		t.Errorf("%q %q %v", r.String(), r.Suffix(), r.Length())
	}
	if s := (Range{3723 * time.Second, 3724*time.Second + 500*time.Millisecond}).Suffix(); s != " (1.02.03-1.02.04,5)" {
		t.Errorf("suffix %q", s)
	}
	for _, bad := range []Range{{}, {5, 5}, {5, 4}, {-1, 4}} {
		if bad.Set() || bad.String() != "" || bad.Suffix() != "" || bad.Length() != 0 || bad.Clean() != (Range{}) {
			t.Errorf("%v counts as a part", bad)
		}
	}
	b, err := json.Marshal(struct {
		Part Range `json:"part,omitzero"`
	}{})
	if err != nil || string(b) != "{}" {
		t.Errorf("the whole media is written as %s, %v", b, err)
	}
}

func TestLocal(t *testing.T) {
	spans := []Span{{0, 10}, {100, 50}, {400, 5}}
	for _, c := range []struct {
		off, n, at int64
		ok         bool
	}{{0, 10, 0, true}, {100, 1, 10, true}, {149, 1, 59, true}, {400, 5, 60, true}, {149, 2, 0, false}, {50, 1, 0, false}, {404, 2, 0, false}} {
		if at, ok := Local(spans, c.off, c.n); at != c.at || ok != c.ok {
			t.Errorf("Local(%d, %d) = %d, %v", c.off, c.n, at, ok)
		}
	}
	if Sum(spans) != 65 {
		t.Error("sum")
	}
}
