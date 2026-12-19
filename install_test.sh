#!/usr/bin/env bash
# Tests install.sh against a fake release: stub curl, sudo and uname on PATH
# serve the release from a temporary folder and record what would be
# installed. Nothing is downloaded or installed. CI runs it; run it locally
# with `bash install_test.sh`.
set -euo pipefail

SCRIPT="$(cd "$(dirname "$0")" && pwd)/install.sh"
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT

# Stubs. curl serves $SRV/release.json for the latest-release API and
# $SRV/<file name> for a download, and fails for a missing file like
# `curl -f` does. sudo logs its arguments instead of running them. uname
# reports $ARCH_NAME.
mkdir -p "$WORK/bin"
cat >"$WORK/bin/curl" <<'EOF'
#!/bin/sh
out="" url=""
while [ $# -gt 0 ]; do
	case "$1" in
	-o) out="$2"; shift 2 ;;
	-*) shift ;;
	*) url="$1"; shift ;;
	esac
done
case "$url" in
*/releases/latest) f="$SRV/release.json" ;;
*) f="$SRV/${url##*/}" ;;
esac
[ -f "$f" ] || { echo "curl: (22) 404 $url" >&2; exit 22; }
if [ -n "$out" ]; then cp "$f" "$out"; else cat "$f"; fi
EOF
cat >"$WORK/bin/sudo" <<'EOF'
#!/bin/sh
echo "$*" >>"$SUDO_LOG"
EOF
cat >"$WORK/bin/uname" <<'EOF'
#!/bin/sh
echo "$ARCH_NAME"
EOF
chmod +x "$WORK/bin/"*

VERSION=v9.9.9
URL="https://github.com/jackykornet/sshctl/releases/download/$VERSION"

# release <name> <arch>... builds a fresh fake release in $WORK/<name> with
# an archive and SHA256SUMS for each arch, and sets SRV to it.
release() {
	SRV="$WORK/$1"
	shift
	mkdir -p "$SRV"
	local arch exe assets=""
	for arch in "$@"; do
		exe="sshctl_${VERSION}_linux_$arch"
		printf '#!/bin/sh\necho %s\n' "$exe" >"$SRV/$exe"
		tar -czf "$SRV/$exe.tar.gz" -C "$SRV" "$exe"
		rm "$SRV/$exe"
		assets="$assets\"browser_download_url\": \"$URL/$exe.tar.gz\",\n"
	done
	(cd "$SRV" && sha256sum ./*.tar.gz | sed 's# \./# #' >SHA256SUMS)
	printf "{\n$assets\"browser_download_url\": \"%s/SHA256SUMS\"\n}\n" "$URL" >"$SRV/release.json"
}

failures=0

# expect <name> <exit code> <output pattern> <install line or "none">
# runs install.sh against $SRV and checks its exit code, that its output
# matches the pattern, and what it asked sudo to install.
expect() {
	local name=$1 want=$2 pattern=$3 install=$4 got=0 out log
	log="$WORK/$name.sudo"
	: >"$log"
	out=$(PATH="$WORK/bin:$PATH" SRV="$SRV" SUDO_LOG="$log" ARCH_NAME="${ARCH_NAME:-x86_64}" \
		bash "$SCRIPT" 2>&1) || got=$?
	local problem=""
	[[ $got == "$want" ]] || problem="exit $got, want $want"
	grep -q -- "$pattern" <<<"$out" || problem="${problem:+$problem; }output lacks \"$pattern\""
	if [[ $install == none ]]; then
		[[ ! -s $log ]] || problem="${problem:+$problem; }installed: $(cat "$log")"
	else
		grep -q -- "$install" "$log" || problem="${problem:+$problem; }did not install \"$install\""
	fi
	if [[ -n $problem ]]; then
		echo "FAIL $name: $problem"
		while IFS= read -r line; do echo "    $line"; done <<<"$out"
		failures=$((failures + 1))
	else
		echo "ok   $name"
	fi
}

release good amd64 arm64
expect good 0 "Checksum OK" "_linux_amd64 /usr/local/bin/sshctl"

ARCH_NAME=aarch64 expect arm64 0 "Checksum OK" "_linux_arm64 /usr/local/bin/sshctl"

release tampered amd64
echo extra >>"$SRV/sshctl_${VERSION}_linux_amd64.tar.gz"
expect tampered 1 "Checksum mismatch" none

release no-sums amd64
rm "$SRV/SHA256SUMS"
sed -i '/SHA256SUMS/d; s/,$//' "$SRV/release.json"
expect no-sums 1 "has no SHA256SUMS" none

release unlisted amd64
: >"$SRV/SHA256SUMS"
expect unlisted 1 "does not list" none

release no-archive arm64
expect no-archive 1 "No release found for linux_amd64" none

ARCH_NAME=riscv64 expect unsupported 1 "Unsupported architecture" none

if ((failures > 0)); then
	echo "$failures failed"
	exit 1
fi
