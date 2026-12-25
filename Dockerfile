# Multi-stage build for raid-exporter.
# Vendor CLIs (perccli/storcli/arcconf) are NOT bundled — mount them from the host at runtime.
FROM golang:1.27.5-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/raid-exporter ./cmd/raid-exporter

FROM gcr.io/distroless/static:latest
COPY --from=build /out/raid-exporter /raid-exporter
EXPOSE 9641
# Vendor CLIs typically require root to talk to the RAID controller.
# Override with --user if you only need the HTTP surface in tests.
ENTRYPOINT ["/raid-exporter"]
