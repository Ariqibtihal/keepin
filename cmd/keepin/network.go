package main

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/netproxy"

	"keepin.my.id/desktop/internal/hostfs"
	"keepin.my.id/desktop/internal/netroute"
)

// readyRoute has r follow the system's proxy settings, keep a proxy's
// password in the system's store, and go the way the settings say.
func readyRoute(r *netroute.Route, dataDir string, cfg netroute.Config) {
	r.System = netproxy.Proxy // the environment's variables come first, as for any Go program
	r.Secrets = secrets(dataDir)
	r.Use(cfg)
}

// secrets is the system's password store for the profile in dataDir: one of
// its own for a test's or a benchmark's, which never sees the user's.
func secrets(dataDir string) mygo.SecretsModule {
	const service = "Keepin"
	own, err := hostfs.DataDir()
	if dataDir == "" || err == nil && strings.EqualFold(filepath.Clean(dataDir), filepath.Clean(own)) {
		return mygo.Secrets.Service(service)
	}
	sum := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(dataDir))))
	return mygo.Secrets.Service(service + " " + hex.EncodeToString(sum[:8]))
}
