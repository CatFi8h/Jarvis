# syntax=docker/dockerfile:1
# Multi-arch image (linux/amd64, linux/arm64): the SPA and the Go binary are
# built on the build machine's platform (no emulation — Go cross-compiles), and
# only the small runtime stage is per target platform.
#
#   docker buildx build --platform linux/amd64,linux/arm64 \
#     --build-arg VERSION=$(git describe --tags --always) --build-arg COMMIT=$(git rev-parse HEAD) .

# 1) SPA: web/ → internal/webui/dist (embedded by the Go build).
FROM --platform=$BUILDPLATFORM node:22-alpine AS web
WORKDIR /src/web
RUN npm install -g pnpm@12.30.1
COPY web/package.json web/pnpm-lock.yaml web/pnpm-workspace.yaml ./
RUN pnpm install --frozen-lockfile
COPY web/ ./
COPY api/ /src/api/
RUN pnpm build

# 2) Go binary with the SPA embedded, cross-compiled for the target.
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
ARG TARGETOS TARGETARCH VERSION=dev COMMIT=
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/internal/webui/dist/ ./internal/webui/dist/
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
      -ldflags="-s -w -X jarvis-bot/internal/platform/buildinfo.Version=${VERSION} -X jarvis-bot/internal/platform/buildinfo.Commit=${COMMIT}" \
      -o /jarvis ./cmd/jarvis

# 3) Runtime: alpine (CA certs, tzdata for Asia/Tbilisi, busybox wget for the
# health check), unprivileged user.
FROM alpine:3.22
RUN apk add --no-cache ca-certificates tzdata \
 && adduser -D -H -u 10001 jarvis \
 && mkdir -p /data && chown jarvis:jarvis /data
COPY --from=build /jarvis /usr/local/bin/jarvis
USER jarvis
WORKDIR /data
ENV WEBAPP_ADDR=:8090
EXPOSE 8090
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8090/healthz >/dev/null || exit 1
ENTRYPOINT ["jarvis"]
