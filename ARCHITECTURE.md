# Keepin architecture

Keepin is one Go codebase for Windows (Phases 1–5), Android (Phase 6, a
preview so far) and Linux (a beta). This page says which code is shared, which is tied to an
operating system or a UI, and how the two meet.

The UI framework is **MyGo native UI** (`github.com/egoist/mygo/ui`), the
owner's decision recorded in PRD v1.2 (K03): drawn by MyGo on the GPU
(Direct3D 11 on Windows), with no WebView, Electron, React or Node.js at
run time. The comparison that preceded the decision is kept in
[docs/ui-framework-evaluation.md](docs/ui-framework-evaluation.md).

## Layers

```
┌───────────────────────────────────────────────────────────────┐
│ Hosts: cmd/keepin (Windows, Linux)  cmd/keepin-engine (CLI)   │
│        cmd/keepin-release (owner's offline release tool)      │
│        cmd/keepin-mobile (Android app, preview)               │
├───────────────────────────────────────────────────────────────┤
│ UI (MyGo): internal/ui — screens, theme, fonts, icons         │
├───────────────────────────────────────────────────────────────┤
│ OS adapters and host packages: internal/hostfs (storage,      │
│   data folder, Explorer), internal/hostexec (components in    │
│   Job Objects), internal/selfupdate (apply on close, roll     │
│   back), internal/dataclean (uninstall's data removal)        │
├───────────────────────────────────────────────────────────────┤
│ Shared core (pure Go, identical on every OS)                  │
│   engine · platform/youtube · platform/ytdlp · planner        │
│   transfer · media/mp4mux · media/mp4check · media/mp4probe   │
│   media/mp3check · media/webm · components · tool             │
│   link · clip (a part of a media) · fsutil · apperr · platform│
│   jobs (queue, queue.json) · history · settings · i18n        │
│   update (signed manifest, checks) · diag (local logs)        │
│   owned (ledger of Keepin's own files) · pictures (JPEG       │
│   thumbnails of the queue and history)                        │
└───────────────────────────────────────────────────────────────┘
```

**Shared core.** Everything that decides what is downloaded and how it
becomes a correct file: link recognition, metadata extraction, format
selection, ranged downloads with retries and cancellation, native MP4
muxing and checks, error codes, the job pipeline, and the optional
components' approval, install and checks. It imports only the Go standard
library, mp4ff and, for the OpenPGP signature of yt-dlp's checksums,
ProtonMail's go-crypto. It never starts a process: it runs a component
through `tool.Runner`, which the host supplies. Progress reaches the host through a
callback, cancellation through `context.Context`, and storage through the
`engine.Storage` interface. It knows no UI framework and no OS API.

**A part of a video.** `internal/clip` is a range on a media's timeline and
the byte spans of a source that hold it. For a job with a part
(`engine.Job.Part`) the engine first reads each source's index: `sidx` or
`moov` in `mp4mux.Plan`, `Cues` in `webm.Plan`, the segment lengths of an HLS
playlist. It downloads those spans one after another into a smaller file and
records them with the resume point (`Track.Cut`), so a run that goes on asks
for the same bytes. A source without an index before its media, or one that
takes no ranges, and what yt-dlp transfers, is downloaded whole
(`Progress.Whole`). `mp4mux.Part` and `webm.Cut` then cut without re-encoding:
the picture starts at the key frame before the part, and an edit list hides
what comes before its start. A player that ignores edit lists shows those
frames, in step with their sound. Opus is cut at packets of up to 20 ms, the
start made exact with the codec delay.

**OS adapters.** Code that only one system has, selected by build
constraints (`_windows.go`, `//go:build !windows`). Today that is
`internal/hostfs`: the Downloads folder (`SHGetKnownFolderPath`), free
space, the hidden job folder and the atomic move into the final name
(`MoveFileEx`), Keepin's data folder (`%LOCALAPPDATA%\Keepin`), the
settings file's replace, showing a file in Explorer, and the Shell's
thumbnail of a saved video, from which `pictures.Store.Fill` makes the
pictures the history lacks. It implements
`engine.Storage` for desktops. `internal/hostexec` is the desktop's
`tool.Runner`: it starts a component's verified executable with separate
arguments, no console and a minimal environment, created suspended and
put in its own Job Object before it runs, so canceling a job, a tool
leaving a process behind, or Keepin exiting ends the whole process tree.

**Linux.** `cmd/keepin` is the app there too, with its own part of the
adapters. `internal/hostfs` finds the XDG folders. `internal/hostexec` starts a
component at the head of a process group, kills the group when the job is
canceled or the tool is done. Should Keepin be killed, the kernel asks the tool
to end (`PR_SET_PDEATHSIG`), and a small shell in the group, waiting on a pipe of
Keepin's, kills the rest. `cmd/keepin/system_other.go` has the desktop open
files, folders and addresses, through MyGo. The package manager owns the
program, so `internal/selfupdate` is left out: `update.Checker` checks the
product `linux`, refuses to download, and the interface opens the release's
page.

**Core state for the UI (Phase 2).** `internal/jobs` runs the queue: at
most four jobs at once (two lookups), ordered snapshots throttled to
250 ms for bytes and immediate for state changes, speed and ETA, cancel,
retry, duplicates and a choice when the preferred quality is missing.
`internal/settings` keeps the settings in a versioned JSON file written
atomically (temporary file, sync, read back, replace); a damaged file
gives the defaults and an error to show, and is kept as
`settings.json.damaged` by the first save; one that cannot be read gives
the defaults too, and is read again before a change is saved to it; a newer
schema is never overwritten. `internal/i18n` holds the interface's strings in every language and
number formats. `internal/link` splits pasted text into lines for bulk
paste. None of these import MyGo, so Android can reuse them.

**Posts of pictures.** A reader that finds a post without a video gives its
pictures as streams of the container `platform.Picture`, numbered by
`Stream.Photo`; the clip of a live photo has its picture's number. The planner
makes one option of them (`planner.Photo`, ID `photos`, or `photos-1.3` for
some), so the queue, its file and a new reading of the post work as for a
video. `Engine.Run` hands such a job to `photos.go`: three transfers side by
side, each file checked by its own header, size and end
(`internal/media/piccheck`) and named by what it is, never by what the server
calls it. Names are claimed and written down for all files before the first is
put in place (`Checkpoint.Files`), so a stop in between ends with every file or
is finished at the next start. A picture is small: one cut off starts over, the
complete ones stay. The history keeps one entry with the names of its files
(`Entry.Files`, all in the folder of `Path`).
**The way out.** `internal/netroute` (core) is the one route of every
request: the system's proxy, none, or the user's own; IPv4, IPv6 or both;
the system's DNS or a resolver over HTTPS. `Route.Transport` is an
`http.RoundTripper` with one inner transport per proxy and per state of the
settings, so a change applies from the next connection on and no connection
of an earlier choice is used again. HTTP(S), SOCKS5 and SOCKS4(a) proxies
are dialed here, without a module of their own; SOCKS5 and SOCKS4a resolve
names themselves. The loopback is always direct. What fails gives a
`*netroute.Failure` under `proxy_failed` or `dns_failed` and is never
replaced by a direct connection or the system's DNS. The host gives it
`System` (`netproxy` of MyGo on the desktop, the phone plugin on Android)
and `Secrets` (`mygo.Secrets`), the only place a proxy's password is
written. yt-dlp gets the same route through its environment, never its command
line: a page on the list of hosts without a proxy is named in `no_proxy`, and
the other hosts yt-dlp asks still go by the proxy. New code makes no
`http.Client` without `Route.Client` or `Route.Transport`. It does not reach
players of the system (a video watched at its address, Android's player),
Android's WebView, or Android's own daily look for an update, which *Settings →
Network* says.

**Hosts and UI.** Programs that wire the core and adapters together and
present them: `cmd/keepin` (the Windows app, Phase 2) and the Phase 1 test
CLI now, the Android app in Phase 6. `internal/ui` is the MyGo view: it
gets the engine, the job manager, the settings store and host functions
(folder dialog, Explorer, window appearance) through `ui.Deps`, so it is
tested with fakes in MyGo's headless `ui.Tester`. A host chooses the `Storage`, the HTTP clients, and
the UI. MyGo is a dependency of the UI and host packages only; it also
offers desktop services (tray, notifications, dialogs, single instance,
updates) that may serve as adapters where PRD rules allow.

**Distribution (Phase 5).** `internal/update` (core) verifies the release
manifest: Ed25519 signatures by keys built into `Keepin.exe` with a
threshold, expiry, a version that only rises, no older app, HTTPS only, the
artifact's size and SHA-256; it keeps the last valid manifest and the
state in `updates\update.json`. Stable uses `manifest.json` and Beta uses
`manifest-beta.json`. Each channel keeps its own highest accepted serial.
A final version follows Stable and a pre-release Beta; a start on another
channel than the last clears the offer and the pending download. The host
schedules checks after the window opens. `internal/releasenotes` supplies
embedded bilingual notes for What's New and the update history. Settings
retain up to 20 version changes locally. `internal/selfupdate` (host) puts a
verified download in place when Keepin closes with no job unfinished:
the new file is run once with `-keepin-probe` and must answer the
manifest's version, is copied beside `Keepin.exe` and swapped in with two
renames (`Keepin.exe.prev` stays as the last valid copy); each start of
the new version is counted in `updates\apply.json` until it shows its
window for 10 s or closes normally, and after two that do not it is taken
back and that release refused. It works the same for the installed copy
and the portable EXE. `internal/dataclean` (host) is what the uninstaller
runs through `Keepin.exe -keepin-remove-data` when the user asks: only
the files Keepin manages go. `cmd/keepin-release` makes the owner's key
pair offline and signs a release's manifest after asking the build its
version. `internal/diag` (core) keeps a local log of codes, platforms,
stages and versions only.

**Keepin's own files (Codex reviews RC2-01, RC2-02, RC3-01, RC3-02, RC4-01, B1-01).**
Keepin removes only files it can prove it made (PRD 10.1). `internal/owned`
keeps the data folder's ledger, `owned.json`. A file is entered before
Keepin creates it, and sealed with its size and SHA-256 once complete. It
counts as Keepin's only while the ledger holds it, it is reached without
a link or junction, and its content proves it. A file still being written
is proven by the size and SHA-256 of the bytes Keepin confirmed writing
(recorded after each sync of a download), only while it holds exactly
those bytes, or by the content it replaces. A matching start proves
nothing about bytes after it. Its time
proves it only while Keepin is writing it. Each writer confirms what it
wrote before it closes the file, then tells the ledger (`Closed`). From
then on, in the same run as after a stop, a file put at the same path is
someone else's, and a download goes on, or goes, only while it still holds
Keepin's bytes. A new file that got no byte is removed as it closes.
When Keepin closes, component downloads stop as the download jobs do,
confirming all they wrote, so the next start goes on from them; a
Keepin ended by force between two confirms leaves its partial whole,
and the download starts over. The download of an update stops too, with
nothing left of it; what a Keepin ended by force left of one goes once the
same release is downloaded and verified, and starts with exactly its bytes.

The state files (`settings.json`, `history.json` and the rest) are written
through a copy named `.<name>-<random>-<SHA-256 of its content>.tmp`. A
copy a stop leaves behind is removed, at the next load or at uninstall,
only when its content still has that hash; a file merely named alike is
never removed.

The component manager and the update checker go through the ledger.
Component files installed before the ledger existed are proven by their
record in `components.json` with a matching hash. The start-up sweep,
upgrades, Hapus and the uninstall clean-up remove nothing else, and a
folder is removed only when it is empty.

A file Keepin cannot prove is its own but which sits at a path Keepin
needs (a changed component file, a partial download an earlier version
left, a damaged update download) is never removed and never blocks: it
is moved whole into `staging\kept\` and the work goes on. A damaged
ledger is kept as `owned.json.damaged` and a new one starts; a ledger
from a newer Keepin is held as it is, never written over, and only the
files this run made count as Keepin's.

yt-dlp and Deno keep their caches in a private temporary folder per run,
outside the data folder, which is removed once the run ends.

**yt-dlp gate (PRD v1.4).** yt-dlp is required for every search and
download. The gate is in the app and the queue, not in the engine:
`ui.Model.ytReady` holds a lookup before any platform is contacted, and
`jobs.Manager.Required` holds every lookup, transfer, retry and resume,
restored jobs too, until `components.Status.Usable`; they go on exactly
once when it is. `components.Manager.Verify` checks the installed files'
hashes at start off the window's thread, running no process.

## Rules

1. The core has no file selected by OS or architecture, and imports no
   `golang.org/x/sys/windows`, `golang.org/x/sys/unix`, `os/exec`,
   `os/signal`, cgo, `internal/hostfs`, or UI framework (MyGo, purego, or
   the previously evaluated Gio).
   `internal/archtest` fails the tests when this breaks.
2. A new OS need gets an interface in the core package that uses it, at
   the moment the core needs it, and an implementation in an adapter. No
   interface is added ahead of its first use.
3. Signed media URLs, tokens and cookies live in memory only and never
   reach logs or errors, on every OS.

## Interfaces, now and planned

| Need | Now | Planned home | Phase |
| --- | --- | --- | --- |
| Storage of results | `engine.Storage`, `hostfs.Local` on the desktop and, in the app's private folder, on Android; `phone.Gallery` copies a result to MediaStore | — | 1 / 6 |
| HTTP, proxies and DNS | `netroute.Route` (`Engine.Net`), over which every client goes; the host sets its `System` proxy and its `Secrets` | — | 1 / 6 |
| Atomic JSON state | `settings.Store` with `Replace` from `hostfs` (Phase 2) | same pattern for queue and history | 2 / 4 |
| External tools (yt-dlp, FFmpeg, Deno) | `tool.Runner`, desktop `hostexec.Runner` (Job Objects); `components.Manager` approves, installs and leases them | Android carries yt-dlp and converts MP3 itself (see below) | 3 |
| Clipboard, Explorer, folder dialog | MyGo clipboard (`OnPaste`), `hostfs.Reveal`, `mygo.Dialog.Open` in `cmd/keepin` | — | 2 |
| Notifications | — | UI host | later |
| Self-update | `update.Checker` (core) and `selfupdate.Updater` (host, file renames) | Android: `update.Checker` too, then the system's installer (`phone.Install`) | 5 / 6 |
| Uninstall data removal | `dataclean.Remove` (host) via `Keepin.exe -keepin-remove-data` | — | 5 |
| Background work | Android: `KeepinDownloadService`, a dataSync foreground service in the host (`cmd/keepin-mobile/phone`) | — | 6 |
| Components | `components.Manager` with the manifest embedded in Keepin.exe; `Verify` at start | component updates ship with Keepin's own | 3 / 5 |

## Portability checks

- `GOOS=android GOARCH=arm64 CGO_ENABLED=0 go build` and `go vet` pass on
  every `internal/...` package except `internal/ui` (MyGo needs cgo on
  Android, through purego, and is built there by its own toolchain), and every core package's test binary links for
  android/arm64 (not yet run on a device).
- `linux/arm64`, `darwin/arm64` and `windows/arm64` build.

## Android (Phase 6)

`cmd/keepin-mobile` is the Android host: MyGo native UI over the shared
core, built into an APK by the MyGo CLI with the Android SDK, the NDK and
JDK 17 (`mygo.json`, [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md)).

- **No downloaded tools.** Android does not let an app run binaries it
  downloads (W^X for app data since Android 10), so there is no component
  manager. TikTok and Facebook have readers in Go (`Engine.Readers`), beside
  those every host has (`internal/engine/readers.go`);
  Instagram and X go through a Python and yt-dlp inside the APK.
- **MP3.** `Engine.MP3` is the host's own converter.
  `cmd/keepin-mobile/mp3` decodes with Android's codecs (NdkMedia) and
  encodes with LAME, linked into the app. The engine checks the result as it
  checks FFmpeg's. A build without LAME does not offer MP3.
- **Updates.** `update.Checker` with `Product: update.Android` follows
  `updates/android-stable.json` or `android-beta.json`. The channel's name is
  inside the signed bytes, so neither product takes the other's release
  although one set of keys signs both. The APK's size and SHA-256 are
  checked, then Android's installer checks its signature against the
  installed app's and asks the user. A build without keys checks nothing.
- **Queue.** `jobs.Manager` runs the downloads as on Windows, one transfer
  at a time, with `queue.json` in the app's private folder. A job that
  Android cut off by ending the process comes back paused, with what it
  saved. At start, `sweep` removes the job folders and empty names no saved
  job uses.
- **Storage.** Results go to `media/` in the app's private folder, which is
  removed with the app. *Simpan ke galeri* copies one into Movies/Keepin or
  Music/Keepin through MediaStore (Android 10 and later, no permission);
  older systems use the document picker.
- **Phone side.** `cmd/keepin-mobile/phone` is a MyGo plugin in Kotlin: the
  foreground service with its notification and pause button, MediaStore,
  and the Share sheet's target for text. A shared link is looked up; nothing
  is downloaded before the user chooses. The service holds a wake lock only
  while the queue works. Android 15 ends it after six hours, which pauses
  the downloads.
- **Network.** Go's own HTTP client, with cgo for the system's DNS. The
  proxy of the network the phone is on comes from the plugin
  (`ConnectivityManager.defaultProxy`), asked for again as the network
  changes and as the user returns to Keepin.
