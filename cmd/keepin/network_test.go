package main

import (
	"testing"

	"keepin.my.id/desktop/internal/hostfs"
)

// A test's profile has a password store of its own, the same at each start.
func TestSecretsOfAProfile(t *testing.T) {
	own, err := hostfs.DataDir()
	if err != nil {
		t.Skip(err)
	}
	if secrets(own) != secrets("") {
		t.Error("the user's data folder has another store than the app")
	}
	dir := t.TempDir()
	if secrets(dir) == secrets("") || secrets(dir) == secrets(t.TempDir()) || secrets(dir) != secrets(dir) {
		t.Error("another profile shares a store")
	}
}
