FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /jarvis ./cmd/jarvis

FROM alpine:3.22
RUN apk add --no-cache ca-certificates tzdata
COPY --from=build /jarvis /usr/local/bin/jarvis
WORKDIR /data
ENV SUBSCRIBERS_FILE=/data/subscribers.json \
    GR_SEARCHES_FILE=/data/gr_searches.json \
    WEBAPP_ADDR=:8090
EXPOSE 8090
ENTRYPOINT ["jarvis"]
