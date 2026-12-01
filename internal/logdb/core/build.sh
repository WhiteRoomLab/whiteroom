#!/bin/sh
# Builds the Ada core and links it into the one object that the Go package takes in (docs 3.6).
set -eu

cd "$(dirname "$0")"

if ! command -v gprbuild >/dev/null 2>&1; then
	echo "build.sh: gprbuild not found; run it in nix develop .#core" >&2
	exit 1
fi

if [ "$(go env GOARCH)" != "$(go env GOHOSTARCH)" ]; then
	echo "build.sh: GOARCH is not GOHOSTARCH; the object would hold the code of the host under the name of another arch" >&2
	exit 1
fi

gprbuild -s -p -q -P ada/core.gpr

out="wrcore_linux_$(go env GOARCH).syso"
tmp=$(mktemp ./wrcore.XXXXXX)
trap 'rm -f "$tmp"' EXIT
ld -r --whole-archive ada/lib/libwrcore.a -o "$tmp"
chmod 644 "$tmp"
mv "$tmp" "$out"
echo "$PWD/$out"
