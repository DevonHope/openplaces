# syntax=docker/dockerfile:1
# OpenPlaces server: one static Go binary (pure-Go SQLite, no cgo) on a
# distroless non-root base. Build from the repo root:
#   docker build -f server/Dockerfile -t openplaces .

# ---- browser libraries, pinned by package-lock.json integrity hashes
FROM --platform=$BUILDPLATFORM node:26-alpine AS webdeps
WORKDIR /w
COPY server/webdeps/package.json server/webdeps/package-lock.json ./
RUN npm ci --ignore-scripts --no-audit --no-fund \
 && mkdir -p /vendor \
 && cd node_modules/maplibre-gl && cp dist/maplibre-gl.mjs dist/maplibre-gl-worker.mjs dist/maplibre-gl.css /vendor/ \
 && cp LICENSE.txt /vendor/maplibre-gl.LICENSE.txt

# ---- server
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
COPY --from=webdeps /vendor/ internal/web/static/vendor/
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w" -o /out/openplaces ./cmd/openplaces

FROM gcr.io/distroless/static-debian12:nonroot
LABEL org.opencontainers.image.title="OpenPlaces" \
      org.opencontainers.image.description="Self-hosted places search and download portal for the OpenPlaces Android app" \
      org.opencontainers.image.licenses="AGPL-3.0-only"
COPY --from=build /out/openplaces /usr/local/bin/openplaces
ENV DATA_DIR=/data LISTEN=:8080
VOLUME /data
EXPOSE 8080
USER nonroot:nonroot
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s CMD ["/usr/local/bin/openplaces", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/openplaces"]
CMD ["serve"]
