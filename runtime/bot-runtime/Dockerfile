FROM node:24-bookworm-slim AS sandbox-build
RUN apt-get update && apt-get install -y --no-install-recommends gcc libc6-dev linux-libc-dev \
    && rm -rf /var/lib/apt/lists/*
COPY external-sandbox.c /tmp/external-sandbox.c
RUN cc -Wall -Wextra -O2 -static -o /tmp/external-sandbox /tmp/external-sandbox.c

FROM node:24-bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates wget \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci --omit=dev && ln -s /app/node_modules/.bin/pi /usr/local/bin/pi
COPY --from=sandbox-build /tmp/external-sandbox /app/external-sandbox
COPY files.mjs service.mjs attachments.mjs llm-catalog.mjs cloud-agents.mjs user-cli.mjs managed-quota.mjs external-cli.mjs external-chat.mjs bot-context.mjs skiff-mcp.mjs chat-stream.mjs ./
RUN install -d -o 1000 -g 1000 -m 0700 /data/user-cli-homes && mkdir -p /data/cloud-agents/bin /data/cloud-agents/home && chown -R 1000:1000 /data/cloud-agents
USER 1000:1000
EXPOSE 8090
CMD ["node","service.mjs"]
