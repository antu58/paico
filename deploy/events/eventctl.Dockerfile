FROM golang:1.26-alpine AS build
WORKDIR /src
COPY --from=tools go.mod go.sum ./
RUN go mod download
COPY --from=tools cmd cmd
COPY --from=tools internal internal
RUN CGO_ENABLED=0 go build -mod=readonly -trimpath -ldflags="-s -w" -o /eventctl ./cmd/eventctl

FROM alpine:3.24.1
COPY --from=build /eventctl /usr/local/bin/eventctl
USER 10001:10001
ENTRYPOINT ["/usr/local/bin/eventctl"]
