ARG GO_BUILD_IMAGE=golang:1.26.0-alpine
ARG ALPINE_IMAGE=alpine:3.24.1

FROM --platform=$BUILDPLATFORM ${GO_BUILD_IMAGE} AS build
ARG TARGETOS
ARG TARGETARCH
ARG GOPROXY=https://proxy.golang.org,direct
ENV GOPROXY=${GOPROXY}

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY migrations ./migrations
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/file-service ./cmd/file-service

FROM ${ALPINE_IMAGE} AS file-service
RUN apk add --no-cache ca-certificates tzdata && \
    addgroup -g 10001 -S fileplatform && \
    adduser -u 10001 -S -G fileplatform fileplatform && \
    install -d -o 10001 -g 10001 -m 0750 /var/lib/file-platform/files
COPY --from=build /out/file-service /usr/local/bin/file-service
COPY migrations/ /opt/file-platform/migrations/
USER 10001:10001
EXPOSE 18301 18302 18303
ENTRYPOINT ["/usr/local/bin/file-service"]
