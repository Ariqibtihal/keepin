package hostexec

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"keepin.my.id/desktop/internal/tool"
)

// needed is a variable no tool runs well without.
const needed = "HOME"

// alive reports whether a process still runs. One that ended but that its
// new parent has not taken note of yet (a zombie) does not.
func alive(pid int) bool {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	_, rest, _ := strings.Cut(string(b), ") ")
	return !strings.HasPrefix(rest, "Z") && !strings.HasPrefix(rest, "X")
}

// TestOutputOfAKilledTreeEnds: a process left behind holds the tool's
// output open; killing it ends the output at once, not after waitDelay.
func TestOutputOfAKilledTreeEnds(t *testing.T) {
	script := filepath.Join(t.TempDir(), "leave")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nsleep 60 &\necho done\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	begun := time.Now()
	if err := (Runner{}).Run(context.Background(), tool.Command{Path: script, Stdout: &out}); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(begun); took > waitDelay/2 {
		t.Errorf("took %v", took)
	}
	if out.String() != "done\n" {
		t.Errorf("output %q", out.String())
	}
}

// TestAProgramJustWritten runs programs the moment they are written, while
// others start beside them and may hold the files open.
func TestAProgramJustWritten(t *testing.T) {
	dir := t.TempDir()
	sh, err := os.ReadFile("/bin/sh")
	if err != nil {
		t.Skip(err)
	}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			for j := range 10 {
				p := filepath.Join(dir, strconv.Itoa(i)+"-"+strconv.Itoa(j))
				if err := os.WriteFile(p, sh, 0o755); err != nil {
					t.Error(err)
					return
				}
				if err := (Runner{}).Run(context.Background(), tool.Command{Path: p, Args: []string{"-c", ":"}, Stdout: io.Discard}); err != nil {
					t.Errorf("run %d-%d: %v", i, j, err)
				}
				os.Remove(p)
			}
		})
	}
	wg.Wait()
}
