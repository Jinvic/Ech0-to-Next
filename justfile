[unix]
set shell := ["bash", "-uc"]

[windows]
set shell := ["pwsh", "-c"]

set unstable

out_name(os) := if os == "windows" { "bin/e2en-" + os + "-amd64.exe" } else { "bin/e2en-" + os + "-amd64" }

[windows]
build os="windows":
    $env:CGO_ENABLED = '0'; \
    $env:GOOS = '{{ os }}'; \
    $env:GOARCH = 'amd64'; \
    $out = "{{ out_name(os) }}"; \
    go build -trimpath -buildvcs=false -o $out ./cmd/ech0-to-next/

[linux]
build os="linux":
    export CGO_ENABLED='0'; \
    export GOOS='{{ os }}'; \
    export GOARCH='amd64'; \
    out="{{ out_name(os) }}"; \
    go build -trimpath -buildvcs=false -o $out ./cmd/ech0-to-next/
