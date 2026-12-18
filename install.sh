
#!/usr/bin/env bash
set -euo pipefail

REPO="jackykornet/sshctl"
INSTALL_DIR="/usr/local/bin"

echo "Installing sshctl..."

# Detect architecture
case "$(uname -m)" in
    x86_64|amd64) ARCH="amd64" ;;
    aarch64|arm64) ARCH="arm64" ;;
    *)
        echo "Unsupported architecture: $(uname -m)"
        exit 1
        ;;
esac

TMP_DIR=$(mktemp -d)
trap 'rm -rf "$TMP_DIR"' EXIT

# Get the latest release's download URLs
API="https://api.github.com/repos/${REPO}/releases/latest"
curl -fsSL "$API" -o "$TMP_DIR/release.json"

# asset_url prints the download URL of the asset matching $1, or nothing.
# A grep that finds no match must not end the script under pipefail.
asset_url() {
    { grep "browser_download_url" "$TMP_DIR/release.json" || true; } |
        { grep "$1" || true; } |
        head -n 1 |
        cut -d '"' -f 4
}

DOWNLOAD_URL=$(asset_url "linux_${ARCH}.tar.gz\"")
SUMS_URL=$(asset_url "/SHA256SUMS\"")

if [[ -z "$DOWNLOAD_URL" ]]; then
    echo "No release found for linux_${ARCH}"
    exit 1
fi

if [[ -z "$SUMS_URL" ]]; then
    echo "The latest release has no SHA256SUMS, so its download cannot be checked."
    echo "Install it by hand instead: https://github.com/${REPO}/blob/main/docs/install.md#manual-download-on-linux"
    exit 1
fi

ARCHIVE="${DOWNLOAD_URL##*/}"

echo "Downloading $DOWNLOAD_URL"

curl -fsSL "$DOWNLOAD_URL" -o "$TMP_DIR/$ARCHIVE"
curl -fsSL "$SUMS_URL" -o "$TMP_DIR/SHA256SUMS"

# Check the archive against the release's SHA256SUMS before using it
EXPECTED=$(awk -v f="$ARCHIVE" '$2 == f || $2 == "*" f { print $1 }' "$TMP_DIR/SHA256SUMS")
if command -v sha256sum >/dev/null 2>&1; then
    ACTUAL=$(sha256sum "$TMP_DIR/$ARCHIVE" | cut -d ' ' -f 1)
else
    ACTUAL=$(shasum -a 256 "$TMP_DIR/$ARCHIVE" | cut -d ' ' -f 1)
fi

if [[ -z "$EXPECTED" ]]; then
    echo "SHA256SUMS does not list $ARCHIVE; nothing was installed."
    exit 1
fi

if [[ "$ACTUAL" != "$EXPECTED" ]]; then
    echo "Checksum mismatch for $ARCHIVE; nothing was installed."
    echo "  expected $EXPECTED"
    echo "  got      $ACTUAL"
    exit 1
fi

echo "Checksum OK"

# Extract archive
tar -xzf "$TMP_DIR/$ARCHIVE" -C "$TMP_DIR"

# Find the versioned executable
BINARY=$(find "$TMP_DIR" -maxdepth 1 -type f \
    -name "sshctl_*_linux_${ARCH}" | head -n 1)

if [[ -z "$BINARY" ]]; then
    echo "Executable not found in archive!"
    exit 1
fi

# Install executable
sudo install -m 755 "$BINARY" "$INSTALL_DIR/sshctl"

echo ""
echo "================================"
echo "sshctl installed successfully!"
echo "================================"
echo ""
echo "Location: $INSTALL_DIR/sshctl"
echo ""
echo "Run: sshctl --help"
