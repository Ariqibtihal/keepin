package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"keepin.my.id/desktop/internal/clip"
	"keepin.my.id/desktop/internal/engine"
	"keepin.my.id/desktop/internal/link"
)

var firstMinute = clip.Range{From: 0, To: time.Minute}

// partEngine tells the parts it was asked for, and has every source whole.
type partEngine struct {
	*fakeEngine
	parts chan clip.Range
}

func (p partEngine) Run(ctx context.Context, job engine.Job, progress func(engine.Progress)) (*engine.Result, error) {
	p.parts <- job.Part
	return p.fakeEngine.Run(ctx, job, func(pr engine.Progress) {
		pr.Whole = true
		progress(pr)
	})
}

// Another part of the same video is another download; the same part is not.
func TestPartsAreJobsOfTheirOwn(t *testing.T) {
	m := New(newFake(), 1)
	defer m.Shutdown(context.Background())
	v := media("aqz-KE-bpKQ")
	other := clip.Range{From: time.Minute, To: 2 * time.Minute}
	for _, part := range []clip.Range{{}, firstMinute, other} {
		if _, err := m.AddPart(v, opt1080, part, "D"); err != nil {
			t.Fatalf("%v: %v", part, err)
		}
	}
	for id, part := range map[int]clip.Range{1: {}, 2: firstMinute, 3: other} {
		if j, err := m.AddPart(v, opt1080, part, "D"); !errors.Is(err, ErrDuplicate) || j.ID != id {
			t.Errorf("%v again: job %d, %v", part, j.ID, err)
		}
	}
	// No part at all is the whole video.
	if j, err := m.AddPart(v, opt1080, clip.Range{From: time.Minute, To: time.Second}, "D"); !errors.Is(err, ErrDuplicate) || j.ID != 1 {
		t.Errorf("an empty part: job %d, %v", j.ID, err)
	}
	m.Cancel(2)
	m.Retry(2)
	if j := m.Snapshot()[1]; j.Duplicate {
		t.Error("a part tried again counts as a second of the whole")
	}
}

func TestPastedLinkIsNoDuplicateOfAPart(t *testing.T) {
	m := New(newFake(), 1)
	defer m.Shutdown(context.Background())
	v := media("aqz-KE-bpKQ")
	if _, err := m.AddPart(v, opt1080, firstMinute, "D"); err != nil {
		t.Fatal(err)
	}
	m.AddLines(link.Lines(v.PageURL), "", "D")
	if j := m.Snapshot()[1]; j.Duplicate {
		t.Errorf("%+v", j)
	}
}

func TestPartReachesTheEngineAfterARestart(t *testing.T) {
	st := &memStore{}
	m := New(newFake(), 1)
	m.Store = st
	if _, err := m.AddPart(media("aqz-KE-bpKQ"), opt1080, firstMinute, "D"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.AddChosen(media("aqz-KE-bpKQ"), opt1080, "D"); err != nil {
		t.Fatal(err)
	}
	if err := m.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	q := st.saved(t)
	if len(q.Jobs) != 2 || q.Jobs[0].Part != firstMinute || strings.Count(st.raw(), `"part"`) != 1 {
		t.Fatalf("saved %s", st.raw())
	}
	eng := partEngine{newFake(), make(chan clip.Range, 4)}
	m = New(eng, 1)
	m.Restore(q)
	m.Resume(1)
	defer m.Shutdown(context.Background())
	select {
	case part := <-eng.parts:
		if part != firstMinute {
			t.Errorf("the engine is asked for %v", part)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("never ran")
	}
	waitFor(t, m, "the source had whole", func(js []Job) bool { return js[0].Whole })
	eng.release <- struct{}{}
	j := waitFor(t, m, "done", func(js []Job) bool { return js[0].State == Done })[0]
	if j.Part != firstMinute {
		t.Errorf("%+v", j)
	}
}

// A queue written by hand, or by an older Keepin.
func TestDamagedPartIsTheWhole(t *testing.T) {
	for _, raw := range []string{`{"id":1,"key":"ab"}`, `{"id":1,"key":"ab","part":{"from":9,"to":3}}`, `{"id":1,"key":"ab","part":{"from":-5,"to":3}}`} {
		var r Record
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			t.Fatal(err)
		}
		r.Dir = "D"
		m := New(newFake(), 1)
		m.Restore(Saved{Jobs: []Record{r}})
		if js := m.Snapshot(); len(js) != 1 || js[0].Part != (clip.Range{}) {
			t.Errorf("%s: %+v", raw, js)
		}
	}
}

func TestLastsIsThePartsLength(t *testing.T) {
	for _, c := range []struct {
		j    Job
		want time.Duration
	}{
		{Job{Duration: time.Hour}, time.Hour},
		{Job{Duration: time.Hour, Part: firstMinute}, time.Minute},
		{Job{Duration: 30 * time.Second, Part: firstMinute}, 30 * time.Second},
		{Job{Part: firstMinute}, time.Minute},
	} {
		if got := c.j.Lasts(); got != c.want {
			t.Errorf("%+v lasts %v, want %v", c.j.Part, got, c.want)
		}
	}
}
