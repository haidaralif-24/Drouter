#!/bin/sh
# Exercise the real installer against a temporary release and a fake network.
set -eu
cd "$(dirname "$0")/.."
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
export work
mkdir "$work/tools" "$work/release"
export DROUTER_BIN_DIR="$work/test bin"
export PATH="$work/tools:$PATH"

cat > "$work/tools/uname" <<'MOCK'
#!/bin/sh
case "$1" in
  -s) echo "${TEST_OS:-Linux}" ;;
  -m) echo "${TEST_ARCH:-x86_64}" ;;
esac
MOCK
cat > "$work/tools/curl" <<'MOCK'
#!/bin/sh
set -eu
while [ "$#" -gt 0 ]; do
  case "$1" in
    https://github.com/haidaralif-24/Drouter/releases/*) url=$1 ;;
    -o) shift; destination=$1 ;;
  esac
  shift
done
echo "$url" >> "$work/requests"
cp "$work/release/${url##*/}" "$destination"
MOCK
chmod +x "$work/tools/"*
cd "$work/release"
cat > drouter-linux-amd64 <<'MOCK'
#!/bin/sh
case "$1" in
  --version) echo "Drouter v1.2.3" ;;
  init) echo "test credentials" ;;
  *) exit 1 ;;
esac
MOCK
cp drouter-linux-amd64 drouter-darwin-arm64
echo 'test unit' > drouter.service
if command -v sha256sum >/dev/null; then
  sha256sum drouter-* drouter.service > SHA256SUMS
else
  shasum -a 256 drouter-* drouter.service > SHA256SUMS
fi
cd - >/dev/null
sh install.sh
grep -q '/latest/download/drouter-linux-amd64$' "$work/requests"
TEST_OS=Darwin TEST_ARCH=arm64 sh install.sh v1.2.3
grep -q '/download/v1.2.3/drouter-darwin-arm64$' "$work/requests"
test "$("$DROUTER_BIN_DIR/drouter" --version)" = 'Drouter v1.2.3'

reject() {
  if "$@" > "$work/error" 2>&1; then
    echo "Unexpected success: $*" >&2
    exit 1
  fi
}
reject sh install.sh ../bad
reject env TEST_ARCH=riscv64 sh install.sh
reject sh install.sh v1.2.4
grep -q 'Unexpected version' "$work/error"

# Isolate system paths and service control, even when testing as root.
mkdir -p "$work/root/etc/systemd/system" "$work/root/var/lib/drouter"
sed -e "s|/etc/|$work/root/etc/|g" -e "s|/usr/local/|$work/root/usr/local/|g" \
    -e "s|/var/lib/|$work/root/var/lib/|g" install.sh > "$work/system.sh"
printf '#!/bin/sh\necho 0\n' > "$work/tools/id"
printf '#!/bin/sh\ntest "$*" = daemon-reload\n' > "$work/tools/systemctl"
chmod +x "$work/tools/id" "$work/tools/systemctl"
sh "$work/system.sh" --systemd
credentials=$work/root/etc/drouter/credentials
test "$(cat "$credentials")" = 'test credentials'
echo 'keep existing' > "$credentials"
echo 'encrypted state' > "$work/root/var/lib/drouter/gateway.state"
sh "$work/system.sh" --systemd
test "$(cat "$credentials")" = 'keep existing'
test "$(cat "$work/root/var/lib/drouter/gateway.state")" = 'encrypted state'
rm "$credentials"
reject sh "$work/system.sh" --systemd
grep -q 'Existing state found' "$work/error"

echo tampered > "$work/release/drouter-linux-amd64"
reject sh install.sh
grep -q 'Checksum mismatch' "$work/error"
: > "$work/release/SHA256SUMS"
reject sh install.sh
grep -q 'Missing or ambiguous checksum' "$work/error"
test "$("$DROUTER_BIN_DIR/drouter" --version)" = 'Drouter v1.2.3'
echo 'Installer tests passed.'
