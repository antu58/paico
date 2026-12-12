FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY third_party/ third_party/
ARG GOPROXY=https://proxy.golang.org,direct
ENV GOPROXY=$GOPROXY
COPY packages/ packages/
COPY resource/ resource/
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/skiff-resource ./resource/cmd/skiff-resource
FROM alpine:3.23
COPY --from=build /out/skiff-resource /usr/local/bin/skiff-resource
USER 1000:1000
ENTRYPOINT ["/usr/local/bin/skiff-resource"]
