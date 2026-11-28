#!/bin/sh
set -eu
root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
target="$root/cmd/tunoryx/web"
valid_font() {
    [ -f "$1" ] && [ "$(wc -c < "$1")" -ge 48 ] && [ "$(head -c 4 "$1")" = wOF2 ]
}
valid_license() {
    [ -f "$1" ] && grep -qi 'SIL OPEN FONT LICENSE' "$1"
}
if valid_font "$target/vazirmatn.woff2" && valid_license "$target/vazirmatn-OFL.txt"; then
    printf '%s\n' 'Vazirmatn is already installed.'
    exit 0
fi
command -v curl >/dev/null 2>&1 || { printf '%s\n' 'curl is required to install Vazirmatn.' >&2; exit 1; }
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT HUP INT TERM
for base in 'https://raw.githubusercontent.com/rastikerdar/vazirmatn/v33.003' 'https://cdn.jsdelivr.net/gh/rastikerdar/vazirmatn@v33.003'; do
    if curl -fLsS --connect-timeout 10 --max-time 60 --retry 1 "$base/fonts/webfonts/Vazirmatn%5Bwght%5D.woff2" -o "$tmp/vazirmatn.woff2" &&
       curl -fLsS --connect-timeout 10 --max-time 60 --retry 1 "$base/OFL.txt" -o "$tmp/vazirmatn-OFL.txt" &&
       valid_font "$tmp/vazirmatn.woff2" && valid_license "$tmp/vazirmatn-OFL.txt"; then
        cp "$tmp/vazirmatn-OFL.txt" "$tmp/vazirmatn.woff2" "$target/"
        printf '%s\n' 'Vazirmatn installed.'
        exit 0
    fi
done
printf '%s\n' 'Vazirmatn installation failed. Check network access or install the official WOFF2 and OFL files in cmd/tunoryx/web.' >&2
exit 1
