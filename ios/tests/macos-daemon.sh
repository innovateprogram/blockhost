#!/bin/bash
set -euo pipefail

root="$(cd "$(dirname "$0")/../.." && pwd)"
out="$1"
tmp="$(mktemp -d)"
wifi=internal/wifisetup/wifisetup.go
term=internal/api/termwelcome.go
cd "$root/daemon"
sed -e 's/unix\.TCGETS/unix.TIOCGETA/' -e 's/unix\.TCSETS/unix.TIOCSETA/' "$wifi" > "$tmp/wifi.go"
sed -e 's/var u syscall\.Utsname/var u struct{ Release, Machine [1]int8 }/' -e 's/syscall\.Uname(&u) == nil/false/' "$term" > "$tmp/term.go"
printf '{"Replace":{"%s":"%s","%s":"%s"}}' "$PWD/$wifi" "$tmp/wifi.go" "$PWD/$term" "$tmp/term.go" > "$tmp/overlay.json"
go build -overlay "$tmp/overlay.json" -o "$out" .
