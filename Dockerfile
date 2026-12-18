# syntax=docker/dockerfile:1
# notmuch-more: read-only web UI for a notmuch index.

# --- 1. CSS: standalone Tailwind CLI (no Node) -------------------------------
FROM debian:trixie-slim AS css
ARG TAILWIND_VERSION=v4.3.5
ARG TAILWIND_SHA256=e47695cee3f0d90623a91f3939b08bdee610eb5ad99340adff9d4145b284d6cc
RUN apt-get update && apt-get install -y --no-install-recommends curl ca-certificates \
 && rm -rf /var/lib/apt/lists/*
RUN curl -fsSL -o /usr/local/bin/tailwindcss \
      https://github.com/tailwindlabs/tailwindcss/releases/download/${TAILWIND_VERSION}/tailwindcss-linux-x64 \
 && echo "${TAILWIND_SHA256}  /usr/local/bin/tailwindcss" | sha256sum -c - \
 && chmod +x /usr/local/bin/tailwindcss
WORKDIR /src
COPY web ./web
COPY internal ./internal
RUN tailwindcss -i web/tailwind/input.css -o /out/app.css --minify

# --- 2. Go binary ------------------------------------------------------------
FROM golang:1.27-trixie AS build
WORKDIR /src
COPY go.mod go.sum* ./
RUN go mod download
COPY . .
COPY --from=css /out/app.css internal/web/static/app.css
RUN go test ./... && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/notmuch-more ./cmd/notmuch-more

# --- 3. Runtime base: notmuch 0.39 from Debian trixie -------------------------
FROM debian:trixie-slim AS runtime
RUN apt-get update && apt-get install -y --no-install-recommends notmuch ca-certificates \
 && rm -rf /var/lib/apt/lists/*
COPY notmuch-config /etc/notmuch-config
ENV NOTMUCH_CONFIG=/etc/notmuch-config HOME=/tmp
USER 1000:1000

# --- 4. App ------------------------------------------------------------------
FROM runtime AS app
COPY --from=build /out/notmuch-more /usr/local/bin/notmuch-more
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/notmuch-more"]
