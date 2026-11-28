#!/bin/sh
set -eu
root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$root"
case "${1:-}" in
    '') [ "$#" -eq 0 ] || exit 2 ;;
    --all) [ "$#" -eq 1 ] || exit 2 ;;
    *) printf '%s\n' 'Usage: scripts/build.sh [--all]' >&2; exit 2 ;;
esac
command -v go >/dev/null 2>&1 || { printf '%s\n' 'Go 1.26 or newer is required.' >&2; exit 1; }
sh scripts/install-font.sh
build() {
    os=$1
    arch=$2
    output=$3
    mkdir -p "$(dirname "$output")"
    printf 'Building %s/%s ...\n' "$os" "$arch"
    CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -buildvcs=false -trimpath -tags with_utls -ldflags='-s -w' -o "$output" ./cmd/tunoryx
    printf 'Built: %s/%s\n' "$root" "$output"
}
if [ "${1:-}" = --all ]; then
    for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64; do
        os=${target%/*}
        arch=${target#*/}
        name=tunoryx
        if [ "$os" = windows ]; then name=tunoryx.exe; fi
        build "$os" "$arch" "dist/$os-$arch/$name"
    done
else
    os=$(go env GOHOSTOS)
    arch=$(go env GOHOSTARCH)
    name=tunoryx
    if [ "$os" = windows ]; then name=tunoryx.exe; fi
    build "$os" "$arch" "$name"
fi
