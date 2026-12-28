package main

import "github.com/egoist/mygo/ui"

// An app built without Keepin's changes to MyGo has pages that stick at their
// ends. If this does not compile, build it with ./cmd/keepin-mobile/patched.
const _ = ui.KeepinPatched
