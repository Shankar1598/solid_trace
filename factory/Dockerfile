FROM golang:1.27-bookworm AS builder

WORKDIR /src

# The modules download first, so a change to the code reuses them. The factory
# module's replace directive needs the CLI's go.mod beside it.
COPY cli/go.mod ./cli/go.mod
COPY factory/go.mod factory/go.sum ./factory/
WORKDIR /src/factory
RUN go mod download

COPY cli /src/cli
COPY factory /src/factory

# SQLite is a cgo library, so the build needs gcc (golang's image has it).
ARG SOLIDTRACE_VERSION=dev
RUN CGO_ENABLED=1 go build -trimpath -ldflags "-s -w -X main.Version=${SOLIDTRACE_VERSION}" \
    -o /out/dispatcher ./cmd/dispatcher

FROM debian:bookworm-slim

RUN apt-get update && apt-get upgrade -y --no-install-recommends && apt-get install -y --no-install-recommends \
    ca-certificates \
    curl \
    git \
    && rm -rf /var/lib/apt/lists/* \
    && useradd --system --uid 10001 --home-dir /var/lib/dispatcher --shell /usr/sbin/nologin dispatcher \
    && mkdir -p /var/lib/dispatcher \
    && chown dispatcher:dispatcher /var/lib/dispatcher

COPY --from=builder /out/dispatcher /usr/local/bin/dispatcher

ENV DISPATCHER_DATABASE=/var/lib/dispatcher/dispatcher.sqlite3
VOLUME /var/lib/dispatcher
WORKDIR /var/lib/dispatcher
USER dispatcher

ENTRYPOINT ["dispatcher"]
