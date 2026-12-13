ARG GOLANG_IMAGE=golang:1.26-alpine
ARG ALPINE_IMAGE=alpine:3.24.1

FROM ${GOLANG_IMAGE} AS builder

WORKDIR /src/gateway
COPY go.mod go.sum ./
RUN go mod download
COPY . ./
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/gateway ./cmd/gateway

FROM ${ALPINE_IMAGE}

RUN apk add --no-cache ca-certificates && \
    addgroup -S gateway && \
    adduser -S gateway -G gateway && \
    mkdir -p /var/lib/gateway && \
    chown gateway:gateway /var/lib/gateway

COPY --from=builder /out/gateway /usr/local/bin/gateway

USER gateway
EXPOSE 8080 8443
HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
    CMD wget -qO- http://127.0.0.1:8080/__gateway/healthz >/dev/null || exit 1
ENTRYPOINT ["/usr/local/bin/gateway"]
CMD ["-config", "/etc/gateway/gateway.yaml"]
