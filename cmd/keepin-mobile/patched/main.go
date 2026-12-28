// Command patched runs a command with a MyGo that has Keepin's changes in it
// (changes.go), as the Android app needs:
//
//	go run ./cmd/keepin-mobile/patched mygo build -platform android/arm64
//	go run ./cmd/keepin-mobile/patched go test ./cmd/keepin-mobile
//
// It copies the module go.mod names into .keepin-mygo, changes the copy, and
// has every go command of the command it runs use it. A change that no longer
// fits, as after MyGo moved on, stops it. go.mod itself keeps to MyGo's own
// releases, and so does Windows.
package main

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

const (
	module = "github.com/egoist/mygo"
	folder = ".keepin-mygo" // in the repository's root, which ignores it
)

func main() {
	log.SetFlags(0)
	log.SetPrefix("patched: ")
	if len(os.Args) < 2 {
		log.Fatal("give the command to run, as: go run ./cmd/keepin-mobile/patched mygo build -platform android/arm64")
	}
	if _, err := os.Stat("mygo.json"); err != nil {
		log.Fatal("run this from the repository's root")
	}
	mod, err := prepare()
	if err != nil {
		log.Fatal(err)
	}
	cmd := exec.Command(os.Args[1], os.Args[2:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	flags := strings.TrimSpace(os.Getenv("GOFLAGS") + ` "-modfile=` + filepath.ToSlash(mod) + `"`)
	cmd.Env = append(os.Environ(), "GOFLAGS="+flags, "KEEPIN_PATCHED_MYGO=1")
	if err := cmd.Run(); err != nil {
		if exit, ok := errors.AsType[*exec.ExitError](err); ok {
			os.Exit(exit.ExitCode())
		}
		log.Fatal(err)
	}
}

// prepare writes the changed copy and the go.mod that names it, whose path
// it returns.
func prepare() (string, error) {
	list := exec.Command("go", "list", "-mod=mod", "-m", "-f", "{{.Dir}}", module)
	list.Env = append(os.Environ(), "GOFLAGS=")
	list.Stderr = os.Stderr
	out, err := list.Output()
	if err != nil {
		return "", fmt.Errorf("finding MyGo: %w", err)
	}
	from := strings.TrimSpace(string(out))
	if from == "" {
		return "", errors.New("MyGo is not downloaded: run go mod download")
	}
	to, stamp := filepath.Join(folder, "mygo"), filepath.Join(folder, "made-of")
	made := fmt.Sprintf("%s\n%q\n", from, changes)
	if b, err := os.ReadFile(stamp); err != nil || string(b) != made {
		if err := errors.Join(os.RemoveAll(stamp), os.RemoveAll(to)); err != nil {
			return "", err
		}
		if err := copyModule(from, to); err != nil {
			return "", err
		}
		for _, c := range changes {
			if err := c.apply(to); err != nil {
				return "", err
			}
		}
		if err := os.WriteFile(stamp, []byte(made), 0o644); err != nil { // last: the copy is whole
			return "", err
		}
	}
	for _, name := range []string{"go.mod", "go.sum"} {
		b, err := os.ReadFile(name)
		if err != nil {
			return "", err
		}
		if name == "go.mod" {
			// A path from the root, which go.mod's stand for wherever this
			// file is: a whole one would be told by every app built.
			b = append(b, "\nreplace "+module+" => ./"+folder+"/mygo\n"...)
		}
		if err := os.WriteFile(filepath.Join(folder, name), b, 0o644); err != nil {
			return "", err
		}
	}
	return filepath.Abs(filepath.Join(folder, "go.mod"))
}

// copyModule copies a module but its tests and what tells of it, which are most
// of it.
func copyModule(from, to string) error {
	var (
		wait  sync.WaitGroup
		mu    sync.Mutex
		fails []error
		slots = make(chan struct{}, 16)
	)
	err := filepath.WalkDir(from, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch filepath.ToSlash(rel) {
			case "benchmarks", "docs", "docs-zh", "examples", "website":
				return filepath.SkipDir
			}
			if d.Name() == "testdata" {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(to, rel), 0o755)
		}
		if strings.HasSuffix(path, "_test.go") || strings.HasSuffix(path, ".test") {
			return nil
		}
		slots <- struct{}{}
		wait.Go(func() {
			defer func() { <-slots }()
			b, err := os.ReadFile(path)
			if err == nil {
				err = os.WriteFile(filepath.Join(to, rel), b, 0o644) // the module's are read-only
			}
			if err != nil {
				mu.Lock()
				defer mu.Unlock()
				fails = append(fails, err)
			}
		})
		return nil
	})
	wait.Wait()
	return errors.Join(append(fails, err)...)
}

// A change replaces a text that a file of the module holds once.
type change struct{ file, old, new string }

func (c change) apply(dir string) error {
	path := filepath.Join(dir, filepath.FromSlash(c.file))
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	s := strings.ReplaceAll(string(b), "\r\n", "\n")
	if n := strings.Count(s, c.old); n != 1 {
		return fmt.Errorf("%s of MyGo holds this %d times, not once; see whether Keepin still needs the change:\n%s", c.file, n, c.old)
	}
	return os.WriteFile(path, []byte(strings.Replace(s, c.old, c.new, 1)), 0o644)
}
