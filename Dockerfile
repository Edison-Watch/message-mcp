# message-mcp remote server. Build arg VARIANT=full|lite (lite = no Telegram, no LINE).
FROM golang:1.27-bookworm AS build
ARG VARIANT=full
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
# go.mod replaces github.com/u2takey/ffmpeg-go with this local copy.
COPY third_party ./third_party
RUN go mod download
COPY . .
RUN tags="goolm"; [ "$VARIANT" = lite ] && tags="goolm notelegram noline"; \
    CGO_ENABLED=1 go build -tags "$tags" -trimpath -ldflags "-s -w -X main.version=$VERSION" \
      -o /out/message-mcp ./cmd/message-mcp

FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates tzdata \
    && rm -rf /var/lib/apt/lists/* && mkdir -p /data
COPY --from=build /out/message-mcp /usr/local/bin/message-mcp
# Runs as root: Railway (and most hosts) mount volumes root-owned, so a
# non-root user could not write /data.
ENV PORT=8080
EXPOSE 8080
# All account sessions and messages live in /data: mount a persistent volume there.
CMD ["sh", "-c", "exec message-mcp --data-dir /data --http :${PORT}"]
