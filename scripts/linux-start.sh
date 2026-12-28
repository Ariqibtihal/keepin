#!/bin/sh
# Starts a built Keepin on a display and checks that its window shows, draws
# and stays, that a second launch leaves the first in charge, and that Keepin
# ends when asked. It uses a data folder of its own and no network.
#
# Usage: xvfb-run -a dbus-run-session -- sh scripts/linux-start.sh path/to/keepin [version]
#
# Needs xdotool and xwd (x11-apps).
set -eu

app=$1
version=${2:-}
work=$(mktemp -d)
pid=
cleanup() {
	[ -z "$pid" ] || kill -KILL "$pid" 2>/dev/null || true
	rm -rf "$work"
}
trap cleanup EXIT
fail() {
	echo "linux-start: $1" >&2
	[ ! -f "$work/log" ] || sed 's/^/  /' "$work/log" >&2
	exit 1
}

# The version, told without a window.
told=$(env -u DISPLAY -u WAYLAND_DISPLAY "$app" -keepin-probe)
[ -z "$version" ] || [ "$told" = "$version" ] || fail "it is version $told, not $version"

export HOME="$work/home" XDG_CONFIG_HOME="$work/config" XDG_DATA_HOME="$work/share" XDG_CACHE_HOME="$work/cache"
mkdir -p "$HOME"
"$app" >"$work/log" 2>&1 &
pid=$!

window=
for _ in $(seq 120); do
	kill -0 "$pid" 2>/dev/null || fail "it ended before its window showed"
	window=$(xdotool search --onlyvisible --name '^Keepin$' 2>/dev/null | head -n 1) || true
	[ -z "$window" ] || break
	sleep 0.5
done
[ -n "$window" ] || fail "no window after a minute"

# Drawn, not one flat color: text alone has dozens of shades.
shades=0
for _ in $(seq 20); do
	shades=$(xwd -silent -id "$window" | od -An -v -tx4 -w4 | sort -u | wc -l)
	[ "$shades" -lt 40 ] || break
	sleep 0.5
done
[ "$shades" -ge 40 ] || fail "its window has only $shades colors"

timeout 30 "$app" >>"$work/log" 2>&1 || fail "a second launch did not hand over to the first"
sleep 5
kill -0 "$pid" 2>/dev/null || fail "it ended by itself"
[ -f "$XDG_DATA_HOME/keepin/settings.json" ] || fail "no settings in the XDG data folder"
mode=$(stat -c %a "$XDG_DATA_HOME/keepin")
[ "$mode" = 700 ] || fail "its data folder has mode $mode, open to others"

kill -TERM "$pid"
for _ in $(seq 40); do
	kill -0 "$pid" 2>/dev/null || break
	sleep 0.5
done
! kill -0 "$pid" 2>/dev/null || fail "it did not end when asked"
code=0
wait "$pid" || code=$?
pid=
[ "$code" -eq 0 ] || fail "it ended with code $code"
echo "linux-start: Keepin $told showed its window ($shades colors) and ended when asked"
