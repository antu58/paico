FROM golang:1.26-alpine AS runner
WORKDIR /src
COPY go.mod go.sum ./
COPY third_party/ third_party/
RUN go mod download
COPY packages packages
COPY node-runner node-runner
RUN CGO_ENABLED=0 go build -trimpath -o /out/node-runner ./node-runner

FROM node:24-bookworm-slim AS sandbox
RUN apt-get update && apt-get install -y --no-install-recommends gcc libc6-dev linux-libc-dev
COPY runtime/bot-runtime/external-sandbox.c /tmp/isolate.c
RUN cc -Wall -Wextra -O2 -static -o /tmp/skiff-sandbox /tmp/isolate.c

FROM docker:29-cli AS client

FROM node:24-bookworm-slim
WORKDIR /opt/skiff
COPY --from=client /usr/local/bin/docker /usr/local/bin/docker
RUN mkdir -p /data/worker-workspaces /data/cloud-agents/bin /data/cloud-agents/home \
    && install -d -m 0700 /data/user-tool-homes /data/user-cli-homes && chown -R 1000:1000 /data
COPY --from=runner /out/node-runner /usr/local/bin/node-runner
COPY --from=sandbox /tmp/skiff-sandbox /usr/local/bin/skiff-sandbox
ENV HOME=/data/cloud-agents/home PATH=/usr/local/bin:/usr/bin:/bin:/data/cloud-agents/bin
USER 1000:1000
ENTRYPOINT ["/usr/local/bin/node-runner"]
