[unix]
set shell := ["bash", "-uc"]

[windows]
set shell := ["pwsh", "-c"]

set unstable

out_name(os) := if os == "windows" { "bin/e2en-" + os + "-amd64.exe" } else { "bin/e2en-" + os + "-amd64" }
version_pkg := "github.com/Jinvic/ech0-to-next/internal/version"

[unix]
version := `git describe --tags --always --dirty 2>/dev/null || echo dev`

[windows]
version := `git describe --tags --always --dirty 2>$null; if ($LASTEXITCODE -ne 0) { 'dev' }`

[windows]
build os="windows":
    $env:CGO_ENABLED = '0'; \
    $env:GOOS = '{{ os }}'; \
    $env:GOARCH = 'amd64'; \
    $out = "{{ out_name(os) }}"; \
    go build -trimpath -buildvcs=false -ldflags "-X {{ version_pkg }}.Version={{ version }}" -o $out ./cmd/ech0-to-next/

[linux]
build os="linux":
    export CGO_ENABLED='0'; \
    export GOOS='{{ os }}'; \
    export GOARCH='amd64'; \
    out="{{ out_name(os) }}"; \
    go build -trimpath -buildvcs=false -ldflags "-X {{ version_pkg }}.Version={{ version }}" -o $out ./cmd/ech0-to-next/
