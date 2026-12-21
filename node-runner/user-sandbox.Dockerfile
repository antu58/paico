FROM node:24-bookworm-slim
RUN apt-get update \
    && apt-get install -y --no-install-recommends bash ca-certificates curl git gh python3 util-linux \
    && rm -rf /var/lib/apt/lists/* \
    && mkdir -p /workspace /run/skiff /run/skills /data/cloud-agents/bin /data/user-tool-home
WORKDIR /opt/pi
COPY package.json package-lock.json ./
RUN npm ci --omit=dev --ignore-scripts && test "$(./node_modules/.bin/pi --version)" = 1.10.0
COPY pi-worker.mjs token-usage.mjs ./
COPY web/network.mjs ./web/
LABEL com.paico.pi-worker="1"
ENV HOME=/run/skiff/home TMPDIR=/tmp PATH=/data/cloud-agents/bin:/usr/local/bin:/usr/bin:/bin
USER 1000:1000
WORKDIR /workspace
CMD ["/bin/sleep", "infinity"]
