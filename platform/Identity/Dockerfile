ARG GOLANG_IMAGE=golang:1.26-alpine
ARG ALPINE_IMAGE=alpine:3.24.1

FROM --platform=$BUILDPLATFORM ${GOLANG_IMAGE} AS builder
ARG TARGETOS
ARG TARGETARCH
ARG GOPROXY

WORKDIR /src/identity

COPY go.mod go.sum ./
RUN go mod download

COPY . ./
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/identity-provider ./cmd/identity-provider && \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/identity-bootstrap ./cmd/identity-bootstrap && \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/identity-migrate ./cmd/identity-migrate

FROM ${ALPINE_IMAGE}

RUN apk add --no-cache ca-certificates && \
    addgroup -S identity && \
    adduser -S identity -G identity

COPY --from=builder /out/identity-provider /usr/local/bin/identity-provider
COPY --from=builder /out/identity-bootstrap /usr/local/bin/identity-bootstrap
COPY --from=builder /out/identity-migrate /usr/local/bin/identity-migrate
COPY --from=builder /src/identity/internal/app/migrations /usr/local/share/identity/migrations

ENV IDENTITY_MIGRATIONS_PATH=/usr/local/share/identity/migrations

USER identity
EXPOSE 18081

ENTRYPOINT ["/usr/local/bin/identity-provider"]
