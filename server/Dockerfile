FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY third_party/network-base-push-sdk/ third_party/network-base-push-sdk/
ARG GOPROXY=https://proxy.golang.org,direct
ENV GOPROXY=$GOPROXY
RUN go mod download
COPY packages/canvas/*.go packages/canvas/
COPY packages/gatewayauth/*.go packages/gatewayauth/
COPY packages/protocol/*.go packages/protocol/
COPY packages/flat-avatars/catalog.go packages/flat-avatars/manifest.json packages/flat-avatars/
COPY packages/soft-avatars/catalog.go packages/soft-avatars/legacy-mapping.json packages/soft-avatars/
COPY server/ server/
COPY runtime/bot-runtime/actions/ runtime/bot-runtime/actions/
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/skiff-server ./server
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/skiff-notification ./server/cmd/skiff-notification
FROM alpine:3.23
RUN addgroup -g 1000 skiff && adduser -D -u 1000 -G skiff skiff && mkdir -p /data/bot-workspaces && chown -R 1000:1000 /data
COPY --from=build /out/skiff-server /usr/local/bin/skiff-server
COPY --from=build /out/skiff-notification /usr/local/bin/skiff-notification
COPY server/assets/skills/ /usr/share/skiff/skills/
ENV SKIFF_SKILLS_DIR=/usr/share/skiff/skills
USER 1000:1000
ENTRYPOINT ["/usr/local/bin/skiff-server"]
