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

# Remove the installed binary.
uninstall:
    rm -f "$HOME/.local/bin/apman"

# Remove build artifacts.
clean:
    rm -rf bin
