//go:build !windows && !linux

package hostexec

import (
	"context"
	"os/exec"
)

var passedHere []string

func systemPath() string { return "/usr/bin:/bin" }

// run starts cmd and kills it when ctx ends. Keepin ships for Windows and
// Linux; this keeps the package building elsewhere for tests.
func run(ctx context.Context, cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			cmd.Process.Kill()
		case <-done:
		}
	}()
	err := cmd.Wait()
	close(done)
	return err
}
