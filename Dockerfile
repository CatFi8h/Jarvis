# 1) SPA: web/ → internal/webui/dist (embedded by the Go build).
FROM node:22-alpine AS web
WORKDIR /src/web
RUN npm install -g pnpm@12.30.1
COPY web/package.json web/pnpm-lock.yaml web/pnpm-workspace.yaml ./
RUN pnpm install --frozen-lockfile
COPY web/ ./
COPY api/ /src/api/
RUN pnpm build

# 2) Go binary with the SPA embedded.
FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/internal/webui/dist/ ./internal/webui/dist/
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /jarvis ./cmd/jarvis

FROM alpine:3.22
RUN apk add --no-cache ca-certificates tzdata
COPY --from=build /jarvis /usr/local/bin/jarvis
WORKDIR /data
ENV WEBAPP_ADDR=:8090
EXPOSE 8090
ENTRYPOINT ["jarvis"]
