set shell := ["bash", "-euo", "pipefail", "-c"]
export CGO_ENABLED := "0"

bin := "bin/apman"
version := `git describe --tags --always --dirty 2>/dev/null || echo dev`

# List available recipes.
default:
    just --list

# Build the standalone binary.
build:
    go build -trimpath -ldflags "-s -w -X main.version={{version}}" -o {{bin}} ./cmd/apman

# Build and run the application.
run *args: build
    ./{{bin}} {{args}}

# Run all tests.
test *args:
    go test {{args}} ./...

# Run tests with a real AppImage fixture.
test-fixture fixture *args:
    APMAN_FIXTURE={{fixture}} go test -count=1 {{args}} ./...

# Run go vet.
vet:
    go vet ./...

# Format Go files.
fmt:
    gofmt -w .

# Check formatting and list files that need formatting.
fmt-check:
    files=$(gofmt -l .); if [ -n "$files" ]; then printf 'Files need gofmt:\n%s\n' "$files"; exit 1; fi

# Run formatting, vet, and test checks.
check: fmt-check vet test

# Tidy Go module dependencies.
tidy:
    go mod tidy

# Build and install the binary for the current user.
install: build
    install -Dm755 {{bin}} "$HOME/.local/bin/apman"
    @echo "Run 'apman register' (or enable it in apman Settings) to open clicked .AppImage files with apman."

# Remove the installed binary.
uninstall:
    rm -f "$HOME/.local/bin/apman"
    rm -f "$HOME/.local/share/applications/apman.desktop"

# Remove build artifacts.
clean:
    rm -rf bin dist

# Build Linux release binary and .tar.gz archive for <arch> (amd64 or arm64).
package-tarball arch="amd64" ver=version:
    #!/usr/bin/env bash
    set -euo pipefail
    ver_clean="{{ver}}"
    ver_clean="${ver_clean#v}"
    bin_dir="dist/apman_linux_{{arch}}"
    stage_dir="dist/stage_linux_{{arch}}"
    rm -rf "$bin_dir" "$stage_dir"
    mkdir -p "$bin_dir" "$stage_dir/share/applications" "$stage_dir/share/icons/hicolor/scalable/apps"
    GOOS=linux GOARCH="{{arch}}" CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version={{ver}}" -o "$bin_dir/apman" ./cmd/apman
    install -Dm755 "$bin_dir/apman" "$stage_dir/apman"
    install -Dm644 packaging/apman.desktop "$stage_dir/share/applications/apman.desktop"
    install -Dm644 assets/brand/icon/apman.svg "$stage_dir/share/icons/hicolor/scalable/apps/apman.svg"
    for size in 16 22 24 32 48 64 128 256 512; do
        install -Dm644 "assets/brand/icon/png/apman-${size}.png" "$stage_dir/share/icons/hicolor/${size}x${size}/apps/apman.png"
    done
    tar -C "$stage_dir" -czf "dist/apman-${ver_clean}-{{arch}}.tar.gz" .
    rm -rf "$stage_dir"

# Build .deb, .rpm, and Arch .pkg.tar.zst packages via nFPM for <arch>.
package arch="amd64" ver=version: (package-tarball arch ver)
    #!/usr/bin/env bash
    set -euo pipefail
    if ! command -v nfpm >/dev/null 2>&1; then
        echo "error: nfpm is required for 'just package' (install via: go install github.com/goreleaser/nfpm/v2/cmd/nfpm@latest)" >&2
        exit 1
    fi
    ver_clean="{{ver}}"
    ver_clean="${ver_clean#v}"
    cfg="$(mktemp /tmp/apman-nfpm.XXXXXX.yaml)"
    trap 'rm -f "$cfg"' EXIT
    sed -e "s|\${GOARCH}|{{arch}}|g" -e "s|\${VERSION}|${ver_clean}|g" packaging/nfpm.yaml > "$cfg"
    nfpm package --config "$cfg" --packager deb --target "dist/apman-${ver_clean}-{{arch}}.deb"
    nfpm package --config "$cfg" --packager rpm --target "dist/apman-${ver_clean}-{{arch}}.rpm"
    nfpm package --config "$cfg" --packager archlinux --target "dist/apman-${ver_clean}-{{arch}}.pkg.tar.zst"
