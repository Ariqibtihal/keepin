package hostexec

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// passedHere are the variables only Linux has: where the user's files and
// temporary files go, the language file names are in, and a system's own
// place for certificates.
var passedHere = []string{"HOME", "TMPDIR", "LANG", "LC_ALL", "LC_CTYPE", "SSL_CERT_FILE", "SSL_CERT_DIR"}

// systemPath is the PATH a tool gets: the system's own folders only.
func systemPath() string { return "/usr/bin:/bin" }

// run starts cmd at the head of a process group of its own and waits for it.
// When ctx ends, or the tool does, the whole group is killed, so that nothing
// a tool starts outlives it. Should Keepin itself be killed, Linux asks the
// tool to end (yt-dlp then removes what it unpacked), and guard ends the group.
func run(ctx context.Context, cmd *exec.Cmd) error {
	// Linux counts the thread that started a process as its parent, and
	// Go may end an idle one: this one stays until the tool is done.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGTERM}
	cmd, err := start(ctx, cmd)
	if err != nil {
		return err
	}
	pid := cmd.Process.Pid
	defer guard(pid)()
	exited, watched := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(watched)
		select {
		case <-ctx.Done():
			_ = unix.Kill(-pid, unix.SIGKILL)
		case <-exited:
		}
	}()
	// The tool's end is seen before Wait takes note of it: until then its
	// number, which is the group's, is given to no other process.
	for {
		err := unix.Waitid(unix.P_PID, pid, nil, unix.WEXITED|unix.WNOWAIT, nil)
		if !errors.Is(err, unix.EINTR) {
			break
		}
	}
	close(exited)
	<-watched
	_ = unix.Kill(-pid, unix.SIGKILL) // what it left behind
	return cmd.Wait()
}

// guard puts a process in the group that ends all of it once Keepin is gone:
// it waits on a pipe that only Keepin holds open. A tool still runs where there
// is no shell for it. The returned function is called once the group was killed.
func guard(group int) (done func()) {
	if runtime.GOOS == "android" { // which ends an app's processes with it
		return func() {}
	}
	r, w, err := os.Pipe()
	if err != nil {
		return func() {}
	}
	defer r.Close()
	// A second for the tool to end by itself first.
	cmd := &exec.Cmd{Path: "/bin/sh", Args: []string{"sh", "-c", "read -r _; sleep 1; kill -KILL 0"}, Dir: "/", Env: []string{"PATH=" + systemPath()},
		Stdin: r, SysProcAttr: &syscall.SysProcAttr{Setpgid: true, Pgid: group}}
	if err := cmd.Start(); err != nil {
		w.Close()
		return func() {}
	}
	return func() {
		_ = cmd.Wait()
		w.Close()
	}
}

// start starts cmd, or a copy of it. A program written a moment ago can be
// busy: another process that Keepin starts right then holds the file open
// until it runs itself (https://go.dev/issue/22315).
func start(ctx context.Context, cmd *exec.Cmd) (*exec.Cmd, error) {
	for wait := 10 * time.Millisecond; ; wait *= 2 {
		err := cmd.Start()
		if !errors.Is(err, unix.ETXTBSY) || wait > time.Second {
			return cmd, err
		}
		select {
		case <-ctx.Done():
			return cmd, err
		case <-time.After(wait):
		}
		cmd = &exec.Cmd{Path: cmd.Path, Args: cmd.Args, Env: cmd.Env, Dir: cmd.Dir, Stdout: cmd.Stdout,
			Stderr: cmd.Stderr, WaitDelay: cmd.WaitDelay, SysProcAttr: cmd.SysProcAttr}
	}
}
