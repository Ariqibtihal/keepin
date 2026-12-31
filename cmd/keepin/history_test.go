package main

import (
	"path/filepath"
	"testing"
	"time"

	"keepin.my.id/desktop/internal/clip"
	"keepin.my.id/desktop/internal/history"
	"keepin.my.id/desktop/internal/jobs"
)

// A finished job's creator and length are still in the history after a
// restart, and the search finds the entry by the creator.
func TestHistoryKeepsTheCreator(t *testing.T) {
	file := filepath.Join(t.TempDir(), "history.json")
	hist := history.New(file, nil)
	if err := hist.Load(); err != nil {
		t.Fatal(err)
	}
	whole := jobs.Job{Key: "a1", Title: "Pagi di pasar", Platform: "youtube", Author: "Ibu Sari", Duration: 75*time.Second + 600*time.Millisecond, Path: "a.mp4"}
	part := whole
	part.Key, part.Part = "b2", clip.Range{From: 10 * time.Second, To: 30 * time.Second}
	for _, j := range []jobs.Job{whole, part} {
		if err := hist.Add(historyEntry(j, time.Now().UTC())); err != nil {
			t.Fatal(err)
		}
	}
	again := history.New(file, nil)
	if err := again.Load(); err != nil {
		t.Fatal(err)
	}
	seconds := map[string]int{"a1": 76, "b2": 20} // of a part, its own length
	if n := again.Len(); n != len(seconds) {
		t.Fatalf("%d entries, want %d", n, len(seconds))
	}
	for _, e := range again.Entries() {
		if e.Author != "Ibu Sari" || e.Seconds != seconds[e.Key] {
			t.Errorf("%s: creator %q, %d s; want %q, %d s", e.Key, e.Author, e.Seconds, "Ibu Sari", seconds[e.Key])
		}
		if !e.Match("ibu sari", "") {
			t.Errorf("%s: the search does not find the creator", e.Key)
		}
	}
}
