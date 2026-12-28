#!/bin/sh
set -eu
version=${1:-}
if [ "$#" -ne 2 ] || ! printf '%s\n' "$version" | grep -Eq '^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'; then
  echo 'Usage: sh scripts/build-release.sh vMAJOR.MINOR.PATCH NEW_DIRECTORY' >&2
  exit 1
fi
out=$2
# Require a new directory so a previous build cannot add unexpected assets.
mkdir "$out"
for os in linux darwin; do
  for arch in amd64 arm64; do
    CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath \
      -ldflags "-s -w -X main.version=$version" -o "$out/drouter-$os-$arch" .
  done
done
cp deploy/drouter.service "$out/"
# The installer distributed with a release always selects that release.
sed "s/^version=latest$/version=$version/" install.sh > "$out/install.sh"
chmod 755 "$out/install.sh"
cd "$out"
if command -v sha256sum >/dev/null; then
  sha256sum drouter-* drouter.service install.sh > SHA256SUMS
else
  shasum -a 256 drouter-* drouter.service install.sh > SHA256SUMS
fi
