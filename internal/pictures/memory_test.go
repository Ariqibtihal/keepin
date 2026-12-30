package pictures

import (
	"image"
	"sync/atomic"
	"testing"
	"time"
)

// Memory goes back once, after the last of several pictures.
func TestMemoryGoesBackAfterPictures(t *testing.T) {
	var times atomic.Int32
	was := giveBack.Swap(new(func() { times.Add(1) }))
	defer giveBack.Store(was)
	data := Encode(image.NewRGBA(image.Rect(0, 0, 8, 8)))
	for range 5 {
		if _, err := Decode(data); err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if n := times.Load(); n != 0 {
		t.Errorf("given back %d times while there was work", n)
	}
	for end := time.Now().Add(20 * time.Second); times.Load() == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("never given back")
		}
	}
	time.Sleep(100 * time.Millisecond)
	if n := times.Load(); n != 1 {
		t.Errorf("given back %d times", n)
	}
}
