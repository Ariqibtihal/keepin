package pictures

import (
	"runtime/debug"
	"sync/atomic"
	"time"
)

// calmFor is how long no picture was worked on before memory is given back.
const calmFor = 1500 * time.Millisecond

var worked atomic.Int64

// giveBack returns to the system what nothing uses any more.
var giveBack atomic.Pointer[func()]

func init() { giveBack.Store(new(debug.FreeOSMemory)) }

// GiveBackSoon has the memory that work on pictures took go back to the system
// once it is over. A photo takes tens of megabytes to read and to draw, and Go
// keeps them for later: for minutes, when little else happens.
func GiveBackSoon() {
	now := worked.Add(1)
	time.AfterFunc(calmFor, func() {
		if worked.Load() == now {
			(*giveBack.Load())()
		}
	})
}
