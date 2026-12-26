# syntax=docker/dockerfile:1

FROM golang:1.25-bookworm AS build
WORKDIR /src

# go.mod may require a newer toolchain; let the Go wrapper fetch it.
ENV GOTOOLCHAIN=auto
ENV CGO_ENABLED=0
ARG VERSION=dev

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN go build -trimpath -buildvcs=false \
      -ldflags="-s -w -X github.com/Jinvic/ech0-to-next/internal/version.Version=${VERSION}" \
      -o /out/e2en ./cmd/ech0-to-next \
 && mkdir -p /out/data

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=build --chown=nonroot:nonroot /out/e2en /app/e2en
COPY --from=build --chown=nonroot:nonroot /out/data /app/data
COPY --chown=nonroot:nonroot config.example.yaml /app/config.example.yaml

EXPOSE 8787
USER nonroot:nonroot
ENTRYPOINT ["/app/e2en"]
CMD ["-config", "/app/config.yaml"]
