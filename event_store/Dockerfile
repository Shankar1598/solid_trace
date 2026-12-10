# Bookworm, as the builder and the final image are, so the library's glibc
# symbols resolve.
FROM rust:1.100-slim-bookworm AS vrl

WORKDIR /vrl

COPY vrl/rust/Cargo.toml vrl/rust/Cargo.lock ./
RUN mkdir src && touch src/lib.rs \
    && cargo build --profile dist --locked \
    && rm -r src

COPY vrl/rust/src src
# The copied code can be older than the stand-in built above, so touch it
# for Cargo to rebuild the crate.
RUN touch src/lib.rs && cargo build --profile dist --locked

FROM golang:1.27-bookworm AS builder
ARG TARGETARCH

WORKDIR /app

RUN apt-get update && apt-get install -y \
    gcc \
    g++

COPY go.mod go.sum ./
RUN go mod download

COPY --from=vrl /vrl/target/dist/libst_vrl.a vrl/lib/linux_${TARGETARCH}/libst_vrl.a
# Go 1.27.4 and later refuse a cgo library with LLVM bitcode sections, which
# Rust's objects keep for a later LTO step. Nothing here uses them.
RUN objcopy --remove-section=.llvmbc --remove-section=.llvmcmd vrl/lib/linux_${TARGETARCH}/libst_vrl.a

COPY . .

RUN CGO_ENABLED=1 go build -o event_store .

FROM debian:bookworm-slim

WORKDIR /app

RUN apt-get update && apt-get upgrade -y --no-install-recommends && apt-get install -y \
    libsqlite3-0 \
    ca-certificates \
    && rm -rf /var/lib/apt/lists/*

COPY --from=builder /app/event_store .

ARG SOLIDTRACE_VERSION=dev
ENV SOLIDTRACE_VERSION=$SOLIDTRACE_VERSION

EXPOSE 4000

CMD ["./event_store"]
