#!/usr/bin/env bash
set -euo pipefail

REPO="${APMAN_REPO:-Naz-Ovh/apman}"
VERSION="latest"
MODE="system"
UNINSTALL=0
FROM_TARBALL=""

ICON_SIZES=(16 22 24 32 48 64 128 256 512)
CURL_FLAGS=(--fail --location --retry 3 --proto '=https' --proto-redir '=https')

usage() {
    cat <<'EOF'
Usage: install.sh [OPTIONS]

Install or uninstall apman from GitHub Releases (or a local release tarball).

Options:
  --version <ver>       Version tag to install (default: latest, e.g. v0.2.0 or 0.2.0)
  --version=<ver>       Same as --version <ver>
  --system              Install system-wide to /usr/local (default; uses sudo if needed)
  --user                Install for current user under ~/.local
  --uninstall           Remove apman binary, desktop entry, and icons for the selected mode
  --from-tarball <path> Install from a local release .tar.gz archive (skips download)
  -h, --help            Show this help message and exit
EOF
}

# Emoji and box-drawing characters need a UTF-8 terminal; others get plain ASCII.
charset=${LC_ALL:-${LC_CTYPE:-${LANG:-}}}
utf8=false
if [[ ${charset,,} == *utf-8* || ${charset,,} == *utf8* ]]; then
    utf8=true
fi

# Prints one status line, led by its emoji on UTF-8 terminals.
say() {
    if [[ "$utf8" == true ]]; then
        printf '%s %s\n' "$1" "$2"
    else
        printf '%s\n' "$2"
    fi
}

fail() {
    say ❌ "apman installer: $*" >&2
    exit 1
}

# Prints one boxed row; an emoji is one character but two columns wide, so it is padded apart from the text.
banner_row() {
    local side=$1 width=$2 emoji=$3 text=$4
    if [[ "$utf8" == true ]]; then
        printf '%s  %s %-*s%s\n' "$side" "$emoji" $((width - 5)) "$text" "$side"
    else
        printf '%s  %-*s%s\n' "$side" $((width - 2)) "$text" "$side"
    fi
}

# Prints the 4-line title box, in apman orange-coral when stdout is a color terminal.
banner() {
    local title=$1 subtitle=$2 width=44 top bottom side color='' reset=''
    ((${#title} + 7 > width)) && width=$((${#title} + 7))
    ((${#subtitle} + 7 > width)) && width=$((${#subtitle} + 7))
    if [[ -t 1 && -z ${NO_COLOR:-} ]]; then
        color=$'\e[38;5;209m' reset=$'\e[0m'
    fi
    if [[ "$utf8" == true ]]; then
        top="╭$(printf '─%.0s' $(seq "$width"))╮" bottom="╰$(printf '─%.0s' $(seq "$width"))╯" side=│
    else
        top="+$(printf -- '-%.0s' $(seq "$width"))+" bottom=$top side='|'
    fi
    printf '%s%s\n' "$color" "$top"
    banner_row "$side" "$width" 📦 "$title"
    banner_row "$side" "$width" ⚡ "$subtitle"
    printf '%s%s\n' "$bottom" "$reset"
}

while [[ $# -gt 0 ]]; do
    case "$1" in
        --version)
            [[ $# -ge 2 ]] || fail "--version requires a value"
            VERSION="$2"
            shift 2
            ;;
        --version=*)
            VERSION="${1#--version=}"
            [[ -n "$VERSION" ]] || fail "--version= requires a non-empty value"
            shift
            ;;
        --system)
            MODE="system"
            shift
            ;;
        --user)
            MODE="user"
            shift
            ;;
        --uninstall)
            UNINSTALL=1
            shift
            ;;
        --from-tarball)
            [[ $# -ge 2 ]] || fail "--from-tarball requires a path"
            FROM_TARBALL="$2"
            shift 2
            ;;
        --from-tarball=*)
            FROM_TARBALL="${1#--from-tarball=}"
            [[ -n "$FROM_TARBALL" ]] || fail "--from-tarball= requires a non-empty path"
            shift
            ;;
        -h|--help)
            usage
            exit 0
            ;;
        *)
            fail "unknown option: $1 (see --help)"
            ;;
    esac
done

detect_platform() {
    local os arch
    os="$(uname -s)"
    [[ "$os" == "Linux" ]] || fail "apman only supports Linux (detected: ${os})"

    arch="$(uname -m)"
    case "$arch" in
        x86_64|amd64)
            ARCH="amd64"
            ;;
        aarch64|arm64)
            ARCH="arm64"
            ;;
        *)
            fail "unsupported architecture: ${arch} (supported: x86_64/amd64, aarch64/arm64)"
            ;;
    esac
}

run_priv() {
    if [[ "$MODE" == "system" && "${EUID:-$(id -u)}" -ne 0 ]]; then
        command -v sudo >/dev/null 2>&1 || fail "root privileges required for --system install (sudo not found; re-run as root or use --user)"
        sudo -- "$@"
    else
        "$@"
    fi
}

refresh_databases() {
    local apps_dir="$1"
    local icon_dir="$2"

    if command -v update-desktop-database >/dev/null 2>&1; then
        run_priv update-desktop-database -q "$apps_dir" || true
    fi
    if command -v gtk-update-icon-cache >/dev/null 2>&1; then
        run_priv gtk-update-icon-cache -q -t -f "$icon_dir" || true
    fi
}

gh_ready() {
    command -v gh >/dev/null 2>&1 && gh auth status --hostname github.com >/dev/null 2>&1
}

# Match v-prefixed SemVer tags.
NUMBER_RE='(0|[1-9][0-9]*)'
PRERELEASE_ID_RE="(${NUMBER_RE}|[0-9]*[A-Za-z-][0-9A-Za-z-]*)"
BUILD_ID_RE='[0-9A-Za-z-]+'
SEMVER_RE="^v?${NUMBER_RE}\.${NUMBER_RE}\.${NUMBER_RE}(-${PRERELEASE_ID_RE}(\.${PRERELEASE_ID_RE})*)?(\+${BUILD_ID_RE}(\.${BUILD_ID_RE})*)?$"

is_release_version() {
    local LC_ALL=C
    [[ $1 =~ $SEMVER_RE ]]
}

http_head_ok() {
    local url="$1"
    if command -v curl >/dev/null 2>&1; then
        curl "${CURL_FLAGS[@]}" --silent --head --output /dev/null "$url"
    elif command -v wget >/dev/null 2>&1; then
        wget -q --spider "$url"
    else
        return 1
    fi
}

http_download_quiet() {
    local url="$1"
    local out="$2"

    if command -v curl >/dev/null 2>&1; then
        curl "${CURL_FLAGS[@]}" --silent --show-error -o "$out" "$url"
    elif command -v wget >/dev/null 2>&1; then
        wget -q -O "$out" "$url"
    else
        fail "curl or wget is required to download release artifacts"
    fi
}

http_download_progress() {
    local url="$1"
    local out="$2"

    if command -v curl >/dev/null 2>&1; then
        local progress=(--silent)
        if [[ -t 2 ]]; then
            progress=(--progress-bar)
        fi
        curl "${CURL_FLAGS[@]}" "${progress[@]}" --show-error -o "$out" "$url"
    elif command -v wget >/dev/null 2>&1; then
        local wflags=(-q)
        if [[ -t 2 ]]; then
            wflags=(-q --show-progress)
        fi
        wget "${wflags[@]}" -O "$out" "$url"
    else
        fail "curl or wget is required to download release artifacts"
    fi
}

resolve_latest_tag() {
    local latest_url="https://github.com/${REPO}/releases/latest"
    local final_url="" tag=""

    if command -v curl >/dev/null 2>&1; then
        final_url="$(curl "${CURL_FLAGS[@]}" --silent --output /dev/null --write-out '%{url_effective}' "$latest_url" || true)"
    elif command -v wget >/dev/null 2>&1; then
        final_url="$(wget --server-response --spider -q "$latest_url" 2>&1 | awk '/^  Location:/ {loc=$2} END {print loc}' | tr -d '\r' || true)"
    elif ! gh_ready; then
        fail "curl, wget, or authenticated gh CLI is required to resolve the latest release"
    fi

    tag="${final_url##*/}"
    if ! is_release_version "$tag" && gh_ready; then
        tag="$(GH_PROMPT_DISABLED=1 gh release view --repo "$REPO" --json tagName --jq .tagName 2>/dev/null || true)"
    fi

    is_release_version "$tag" ||
        fail "could not find the latest release from ${REPO}. For a private repo, sign in with gh auth login"
    printf '%s\n' "v${tag#v}"
}

verify_checksum() {
    local checksums_file="$1"
    local archive_path="$2"
    local archive_name expected actual

    archive_name="$(basename "$archive_path")"
    expected="$(awk -v name="$archive_name" '$2 == name || $2 == ("*" name) { print $1; exit }' "$checksums_file")"
    [[ -n "$expected" ]] || fail "checksum for ${archive_name} not found in $(basename "$checksums_file")"

    if command -v sha256sum >/dev/null 2>&1; then
        actual="$(sha256sum "$archive_path" | awk '{print $1}')"
    elif command -v shasum >/dev/null 2>&1; then
        actual="$(shasum -a 256 "$archive_path" | awk '{print $1}')"
    else
        fail "sha256sum or shasum is required to verify download checksum"
    fi

    [[ "$actual" == "$expected" ]] || fail "checksum verification failed for ${archive_name} (expected ${expected}, got ${actual})"
}

if [[ "$MODE" == "system" ]]; then
    BIN_DIR="/usr/local/bin"
    DATA_DIR="/usr/local/share"
else
    BIN_DIR="${HOME}/.local/bin"
    DATA_DIR="${XDG_DATA_HOME:-${HOME}/.local/share}"
fi

APPS_DIR="${DATA_DIR}/applications"
ICON_THEME_DIR="${DATA_DIR}/icons/hicolor"

if [[ "$UNINSTALL" -eq 1 ]]; then
    banner "apman uninstall" "AppImage manager for Linux"
    say 🧹 "Removing apman (${MODE} mode)..."
    run_priv rm -f "${BIN_DIR}/apman"
    run_priv rm -f "${APPS_DIR}/apman.desktop"
    run_priv rm -f "${ICON_THEME_DIR}/scalable/apps/apman.svg"
    for size in "${ICON_SIZES[@]}"; do
        run_priv rm -f "${ICON_THEME_DIR}/${size}x${size}/apps/apman.png"
    done
    say 🔄 "Refreshing desktop and icon caches..."
    refresh_databases "$APPS_DIR" "$ICON_THEME_DIR"
    say ✅ "Removed apman from ${BIN_DIR} and ${DATA_DIR}"
    exit 0
fi

detect_platform

TMP_DIR="$(mktemp -d)"
cleanup() {
    rm -rf -- "$TMP_DIR"
}
trap cleanup EXIT

TAG=""
TARBALL_PATH=""

if [[ -n "$FROM_TARBALL" ]]; then
    [[ -f "$FROM_TARBALL" ]] || fail "tarball not found: ${FROM_TARBALL}"
    TARBALL_PATH="$FROM_TARBALL"
    banner "apman (local)" "AppImage manager for Linux"
    say 📦 "Extracting $(basename "$TARBALL_PATH")..."
else
    if [[ "$VERSION" == "latest" ]]; then
        TAG="$(resolve_latest_tag)"
    else
        is_release_version "$VERSION" || fail "invalid release version ${VERSION} (see --help)"
        TAG="v${VERSION#v}"
    fi

    VER_NO_V="${TAG#v}"
    ARCHIVE_NAME="apman_${VER_NO_V}_linux_${ARCH}.tar.gz"
    BASE_URL="https://github.com/${REPO}/releases/download/${TAG}"
    TARBALL_PATH="${TMP_DIR}/${ARCHIVE_NAME}"
    CHECKSUMS_PATH="${TMP_DIR}/checksums.txt"

    SOURCE=""
    if http_head_ok "${BASE_URL}/${ARCHIVE_NAME}"; then
        SOURCE="http"
    elif gh_ready; then
        SOURCE="gh"
    else
        fail "could not find apman ${TAG} (${ARCHIVE_NAME}) on GitHub. For a private repo, sign in with gh auth login"
    fi

    banner "apman ${TAG}" "AppImage manager for Linux"
    say 📦 "Downloading ${ARCHIVE_NAME} (${TAG})..."
    if [[ "$SOURCE" == "http" ]]; then
        http_download_progress "${BASE_URL}/${ARCHIVE_NAME}" "$TARBALL_PATH" ||
            fail "could not download ${ARCHIVE_NAME}"
        http_download_quiet "${BASE_URL}/checksums.txt" "$CHECKSUMS_PATH" ||
            fail "could not download checksums.txt"
    else
        GH_PROMPT_DISABLED=1 gh release download "$TAG" --repo "$REPO" \
            --pattern "$ARCHIVE_NAME" --output "$TARBALL_PATH" ||
            fail "could not download ${ARCHIVE_NAME} via gh"
        GH_PROMPT_DISABLED=1 gh release download "$TAG" --repo "$REPO" \
            --pattern "checksums.txt" --output "$CHECKSUMS_PATH" ||
            fail "could not download checksums.txt via gh"
    fi

    say 🔐 "Verifying SHA-256 checksum..."
    verify_checksum "$CHECKSUMS_PATH" "$TARBALL_PATH"
fi

EXTRACT_DIR="${TMP_DIR}/extract"
mkdir -p "$EXTRACT_DIR"
tar -xzf "$TARBALL_PATH" -C "$EXTRACT_DIR" ||
    fail "could not extract release archive"

BIN_SRC="${EXTRACT_DIR}/apman"
DESKTOP_SRC="${EXTRACT_DIR}/share/applications/apman.desktop"
SVG_SRC="${EXTRACT_DIR}/share/icons/hicolor/scalable/apps/apman.svg"

[[ -s "$BIN_SRC" ]] || fail "archive missing apman binary"
[[ -f "$DESKTOP_SRC" ]] || fail "archive missing share/applications/apman.desktop"
[[ -f "$SVG_SRC" ]] || fail "archive missing share/icons/hicolor/scalable/apps/apman.svg"

DESKTOP_RENDERED="${TMP_DIR}/apman.desktop"
sed "s|^Exec=.*|Exec=${BIN_DIR}/apman %F|" "$DESKTOP_SRC" > "$DESKTOP_RENDERED"

say 📂 "Installing binary, desktop entry, and icons (${MODE} mode)..."
# Stage beside the destination so replacement is atomic, even if apman is currently running.
run_priv bash -e -c '
    src=$1
    dst=$2
    dir=${dst%/*}
    mkdir -p -- "$dir"
    staged=$(mktemp -- "$dir/.apman.XXXXXXXX")
    trap '\''rm -f -- "$staged"'\'' EXIT
    install -m 0755 -- "$src" "$staged"
    mv -fT -- "$staged" "$dst"
' bash "$BIN_SRC" "${BIN_DIR}/apman"

run_priv install -Dm644 "$DESKTOP_RENDERED" "${APPS_DIR}/apman.desktop"
run_priv install -Dm644 "$SVG_SRC" "${ICON_THEME_DIR}/scalable/apps/apman.svg"
for size in "${ICON_SIZES[@]}"; do
    png_src="${EXTRACT_DIR}/share/icons/hicolor/${size}x${size}/apps/apman.png"
    [[ -f "$png_src" ]] || fail "archive missing share/icons/hicolor/${size}x${size}/apps/apman.png"
    run_priv install -Dm644 "$png_src" "${ICON_THEME_DIR}/${size}x${size}/apps/apman.png"
done

say 🔄 "Refreshing desktop and icon caches..."
refresh_databases "$APPS_DIR" "$ICON_THEME_DIR"

if [[ -n "$TAG" ]]; then
    say ✅ "Installed apman ${TAG} to ${BIN_DIR}/apman"
else
    say ✅ "Installed apman to ${BIN_DIR}/apman"
fi

if [[ "$MODE" == "user" ]] && [[ ":${PATH}:" != *":${BIN_DIR}:"* ]]; then
    say ⚠ "${BIN_DIR} is not in your PATH. Add it to your shell profile to run 'apman' directly."
fi
say 💡 "Run 'apman register' (or enable it in apman Settings) to open clicked .AppImage files."
