#!/bin/sh
# Install Drouter from its public GitHub releases. No service is started.
set -eu
version=latest
systemd=no
usage='Usage: sh install.sh [--systemd] [vMAJOR.MINOR.PATCH]'
fail() { printf '%s\n' "$*" >&2; exit 1; }

case ${1:-} in
  -h|--help) echo "$usage"; exit 0 ;;
  --systemd) systemd=yes; shift ;;
esac
[ "$#" -le 1 ] || fail "$usage"
if [ "$#" -eq 1 ]; then version=$1; fi
releases=https://github.com/haidaralif-24/Drouter/releases
if [ "$version" = latest ]; then
  base=$releases/latest/download
else
  case "$version" in *[!v0-9.]*) fail "$usage" ;; esac
  printf '%s\n' "$version" | grep -Eq '^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$' || fail "$usage"
  base=$releases/download/$version
fi

case $(uname -s) in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  *) fail 'Drouter supports Linux and macOS.' ;;
esac
case $(uname -m) in
  x86_64|amd64) arch=amd64 ;;
  arm64|aarch64) arch=arm64 ;;
  *) fail 'Drouter supports x86-64 and arm64 CPUs.' ;;
esac

if [ "$systemd" = yes ]; then
  [ "$os" = linux ] && [ "$(id -u)" = 0 ] && command -v systemctl >/dev/null ||
    fail 'Use sudo sh install.sh --systemd on a Linux host with systemd.'
  bin=/usr/local/bin
  credentials=/etc/drouter/credentials
  if [ -e "$credentials" ]; then
    [ -s "$credentials" ] || fail "Empty $credentials. Restore your original credentials."
  elif [ -e /var/lib/drouter/gateway.state ]; then
    fail "Existing state found. Restore $credentials before upgrading."
  fi
else
  bin=${DROUTER_BIN_DIR:-"$HOME/.local/bin"}
  case "$bin" in /*) ;; *) fail 'DROUTER_BIN_DIR must be an absolute path.' ;; esac
fi
command -v curl >/dev/null || fail 'Install curl and retry.'
umask 077
tmp=$(mktemp -d)
staged=
cleanup() {
  rm -rf "$tmp"
  if [ -n "$staged" ]; then rm -f "$staged"; fi
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

fetch() {
  curl --proto '=https' --proto-redir '=https' --fail --silent --show-error \
    --location --retry 3 --connect-timeout 15 --max-time 180 "$base/$1" -o "$tmp/$1"
}
verified_download() {
  expected=$(awk -v name="$1" '$2 == name {print $1}' "$tmp/SHA256SUMS")
  [ "${#expected}" -eq 64 ] || fail "Missing or ambiguous checksum for $1"
  fetch "$1"
  if command -v sha256sum >/dev/null; then
    actual=$(sha256sum < "$tmp/$1")
  elif command -v shasum >/dev/null; then
    actual=$(shasum -a 256 < "$tmp/$1")
  else
    fail 'Install sha256sum or shasum and retry.'
  fi
  [ "${actual%% *}" = "$expected" ] || fail "Checksum mismatch for $1"
}

asset=drouter-$os-$arch
fetch SHA256SUMS
verified_download "$asset"
if [ "$systemd" = yes ]; then verified_download drouter.service; fi

# Stage in the destination directory for an atomic swap, including on upgrades.
(umask 022; mkdir -p "$bin")
[ ! -d "$bin/drouter" ] || fail "$bin/drouter is a directory."
staged=$(mktemp "$bin/.drouter.XXXXXXXX")
install -m 0755 "$tmp/$asset" "$staged"
reported=$("$staged" --version)
if [ "$version" != latest ]; then
  [ "$reported" = "Drouter $version" ] || fail "Unexpected version $reported"
fi
mv -f "$staged" "$bin/drouter"
staged=
echo "Installed $reported at $bin/drouter"

if [ "$systemd" = yes ]; then
  install -d -m 0700 /etc/drouter
  if [ ! -e "$credentials" ]; then
    staged=$(mktemp /etc/drouter/.credentials.XXXXXXXX)
    "$bin/drouter" init > "$staged"
    ln "$staged" "$credentials"
    echo "Created $credentials. Back it up privately."
  fi
  install -m 0644 "$tmp/drouter.service" /etc/systemd/system/drouter.service
  systemctl daemon-reload
  echo 'First install: sudo systemctl enable --now drouter'
  echo 'Upgrade: sudo systemctl restart drouter'
fi
