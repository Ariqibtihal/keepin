package settings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOwnTint(t *testing.T) {
	for _, c := range []struct {
		hue, strength int
		want          string
	}{{0, 0, "own:0:0"}, {212, 64, "own:210:60"}, {359, 97, "own:0:100"}, {-10, 500, "own:350:100"}} {
		got := OwnTint(c.hue, c.strength)
		if got != c.want {
			t.Errorf("OwnTint(%d, %d) = %q, want %q", c.hue, c.strength, got, c.want)
		}
		if h, s, ok := ReadOwnTint(got); !ok || OwnTint(h, s) != got {
			t.Errorf("%q does not read back", got)
		}
	}
	for _, bad := range []string{"", "sea", "own:", "own:1:2", "own:10:20:30", "own:400:10", "own:10:20 "} {
		if _, _, ok := ReadOwnTint(bad); ok {
			t.Errorf("%q reads as a mixed tint", bad)
		}
	}
}

// What an older Keepin saved stays, and what nobody knows gives way.
func TestLookIsKeptAndChecked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	st := Store{Path: path}
	for _, c := range []struct {
		name, in    string
		tint, dark  string
		kind        string
		clear, blur int
	}{
		{"an older profile", `{"schemaVersion":1,"tint":"sea"}`, "sea", "sea", "", 0, 0},
		{"another in the dark", `{"schemaVersion":1,"tint":"own:210:60","tintDark":"keepin","backdrop":{"kind":"picture","clear":40,"blur":10}}`, "own:210:60", "", "picture", 40, 10},
		{"nonsense", `{"schemaVersion":1,"tint":"x","tintDark":"own:7:7","backdrop":{"kind":"video","clear":40}}`, "", "", "", 0, 0},
		{"out of range", `{"schemaVersion":1,"tintDark":"neon","backdrop":{"kind":"glow","clear":900,"blur":-3}}`, "", "neon", "glow", 100, 0},
	} {
		if err := os.WriteFile(path, []byte(c.in), 0o600); err != nil {
			t.Fatal(err)
		}
		s, err := st.Load()
		if err != nil {
			t.Fatal(err)
		}
		if s.Tint != c.tint || s.DarkTint() != c.dark || s.Backdrop != (Backdrop{Kind: c.kind, Clear: c.clear, Blur: c.blur}) {
			t.Errorf("%s: %q, %q, %+v", c.name, s.Tint, s.DarkTint(), s.Backdrop)
		}
	}
	if b := (Backdrop{Kind: BackdropWaves, Speed: 900, Force: -900, Often: 30}).normal(); b.Speed != 100 || b.Force != -100 || b.Often != 30 {
		t.Errorf("out of range: %+v", b)
	}
	if _, err := st.Update(func(s *Settings) { s.Glass, s.Backdrop = true, Backdrop{Kind: BackdropWaves, Clear: 50, Moves: true} }); err != nil {
		t.Fatal(err)
	}
	if s, err := (&Store{Path: path}).Load(); err != nil || !s.Glass || s.Backdrop != (Backdrop{Kind: BackdropWaves, Clear: 50, Moves: true}) {
		t.Errorf("glass %v, %+v, %v", s.Glass, s.Backdrop, err)
	}
	odd := Settings{Backdrop: Backdrop{Kind: BackdropPicture, X: -9000, Y: 700, Zoom: 5000, Mix: "plaid"}}.Normalize().Backdrop
	if odd != (Backdrop{Kind: BackdropPicture, X: -500, Y: 500, Zoom: MaxZoom}) {
		t.Errorf("out of range: %+v", odd)
	}
	for in, want := range map[string]int{`{"schemaVersion":1,"glass":true}`: RowsDefault, `{"schemaVersion":1,"rows":0}`: 0, `{"schemaVersion":1,"rows":80}`: 80, `{"schemaVersion":1,"rows":-7}`: 0, `{"schemaVersion":1,"rows":900}`: 100} {
		if err := os.WriteFile(path, []byte(in), 0o600); err != nil {
			t.Fatal(err)
		}
		if s, err := (&Store{Path: path}).Load(); err != nil || s.RowsShare() != want {
			t.Errorf("%s: cards of %d, not %d; %v", in, s.RowsShare(), want, err)
		}
	}
	var s Settings
	s.Tint = "sea"
	s.SetDarkTint(TintKeepin)
	if s.DarkTint() != TintKeepin {
		t.Error("Keepin's own colors cannot be chosen for the dark")
	}
	if b, _ := json.Marshal(Defaults()); strings.Contains(string(b), "backdrop") || strings.Contains(string(b), "tintDark") {
		t.Errorf("the defaults save what nobody chose: %s", b)
	}
}
