FROM node:24-bookworm-slim AS sandbox-build
RUN apt-get update && apt-get install -y --no-install-recommends gcc libc6-dev linux-libc-dev \
    && rm -rf /var/lib/apt/lists/*
COPY external-sandbox.c /tmp/external-sandbox.c
RUN cc -Wall -Wextra -O2 -static -o /tmp/external-sandbox /tmp/external-sandbox.c

FROM node:24-bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates git gh wget \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci --omit=dev --ignore-scripts && test "$(./node_modules/.bin/pi --version)" = 1.10.0
ENV PI_OFFLINE=1
COPY --from=sandbox-build /tmp/external-sandbox /app/external-sandbox
COPY actions/*.json ./actions/
COPY web/*.mjs ./web/
COPY files.mjs service.mjs attachments.mjs cloud-agents.mjs user-cli.mjs stage-google.mjs device-tools.mjs external-cli.mjs external-chat.mjs token-usage.mjs pi-models.mjs pi-rpc.mjs codex-quota.mjs bot-context.mjs memory-projection.mjs skiff-mcp.mjs chat-stream.mjs ./
RUN install -d -o 1000 -g 1000 -m 0700 /run/paico-pi /data/user-tool-homes /data/user-cli-homes && mkdir -p /data/cloud-agents/bin /data/cloud-agents/home && chown -R 1000:1000 /data/cloud-agents
USER 1000:1000
EXPOSE 8090
CMD ["node","service.mjs"]
