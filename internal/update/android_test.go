package update

import (
	"context"
	"crypto/ed25519"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func androidChecker(h *channels, s signer, dir, channel, running string) *Checker {
	return productChecker(h, s, Android, dir, channel, running)
}

func productChecker(h *channels, s signer, product, dir, channel, running string) *Checker {
	return New(Config{URL: h.srv.URL + "/{channel}.json", Keys: Keys{Public: map[string]ed25519.PublicKey{KeyID(s.pub): s.pub}, Threshold: 1},
		Product: product, Channel: channel, Running: running, Dir: dir, HTTP: h.srv.Client(), Now: func() time.Time { return now }})
}

// Android follows manifests of its own, whose download is an APK that goes
// once its version runs.
func TestAndroidFollowsItsOwnManifests(t *testing.T) {
	h, s, dir := newChannels(t), newSigner(t), t.TempDir()
	h.publish(t, s, "stable", 9, "0.9.0") // Windows'
	want := h.publish(t, s, "android-stable", 3, "0.4.1")
	c := androidChecker(h, s, dir, "", "0.4.0")
	a, err := c.Check(context.Background())
	if err != nil || a == nil || *a != want {
		t.Fatalf("offer %+v, %v", a, err)
	}
	path, err := c.Download(context.Background(), nil)
	if err != nil || filepath.Ext(path) != ".apk" {
		t.Fatalf("download %q, %v", path, err)
	}
	// Kept over a restart, as Android ends the app when it is allowed to
	// install, and given again without asking the network.
	h.mu.Lock()
	h.apps = map[string][]byte{}
	h.mu.Unlock()
	again := androidChecker(h, s, dir, "", "0.4.0")
	if st := again.State(); st.Ready == "" {
		t.Fatalf("the download is forgotten: %+v", st)
	}
	if p, err := again.Download(context.Background(), nil); err != nil || p != path {
		t.Fatalf("again %q, %v", p, err)
	}
	if st := androidChecker(h, s, dir, "", "0.4.1").State(); st.Available != nil {
		t.Errorf("the version that runs is offered: %+v", st)
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("the installed APK is kept")
	}
	for _, p := range h.asked {
		if !strings.HasPrefix(p, "/android-stable") && !strings.HasPrefix(p, "/Keepin-0.4.1") {
			t.Errorf("asked for %s", p)
		}
	}
}

// One set of keys signs for all: none takes another's manifest, even served
// in place of its own.
func TestNoProductTakesTheOthersRelease(t *testing.T) {
	h, s := newChannels(t), newSigner(t)
	products := []string{"", Android, Linux}
	for _, ch := range []string{ChannelStable, ChannelBeta} {
		for _, own := range products {
			for _, other := range products {
				h.publish(t, s, Served(other, ch), 5, "9.0.0")
				h.manifests[Served(own, ch)+".json"] = h.manifests[Served(other, ch)+".json"]
				a, err := productChecker(h, s, own, t.TempDir(), ch, "0.5.0").Check(t.Context())
				if own == other {
					if a == nil || err != nil {
						t.Errorf("%q does not take its own %s: %v", own, ch, err)
					}
				} else if a != nil || !errors.Is(err, ErrChannel) {
					t.Errorf("%q takes the %s of %q: %+v, %v", own, ch, other, a, err)
				}
			}
		}
	}
	for _, served := range []string{"android-linux-stable", "linux-android-stable", "linux-", "linux", "windows-stable"} {
		if ValidChannel(channelOf(served)) {
			t.Errorf("%q is a channel", served)
		}
	}
	h.publish(t, s, "android-stable", 6, "9.0.0-beta.1")
	if a, err := androidChecker(h, s, t.TempDir(), "", "0.4.0").Check(context.Background()); a != nil || !errors.Is(err, ErrChannel) {
		t.Errorf("a pre-release on Android's Stable: %+v, %v", a, err)
	}
}

// Linux is told of a new version and fetches nothing of it: the package
// manager does.
func TestLinuxIsOnlyTold(t *testing.T) {
	h, s := newChannels(t), newSigner(t)
	want := h.publish(t, s, "linux-beta", 3, "0.6.0-beta.2")
	c := productChecker(h, s, Linux, t.TempDir(), "", "0.6.0-beta.1")
	if a, err := c.Check(t.Context()); err != nil || a == nil || *a != want {
		t.Fatalf("offer %+v, %v", a, err)
	}
	if p, err := c.Download(t.Context(), nil); p != "" || !errors.Is(err, errToldOnly) {
		t.Errorf("download %q, %v", p, err)
	}
	if _, _, ok := c.ReadyToApply(); ok || c.DownloadDue() {
		t.Error("something is to be put in place")
	}
	for _, p := range h.asked {
		if p != "/linux-beta.json" {
			t.Errorf("asked for %s", p)
		}
	}
}
