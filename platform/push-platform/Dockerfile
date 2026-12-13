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
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/push-service ./cmd/push-service

FROM ${ALPINE_IMAGE} AS push-service
RUN apk add --no-cache ca-certificates tzdata && \
    addgroup -g 10001 -S pushplatform && \
    adduser -u 10001 -S -G pushplatform pushplatform
COPY --from=build /out/push-service /usr/local/bin/push-service
COPY migrations/ /opt/push-platform/migrations/
USER 10001:10001
EXPOSE 18311
ENTRYPOINT ["/usr/local/bin/push-service"]
