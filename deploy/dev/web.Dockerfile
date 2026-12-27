FROM node:24-alpine AS web
WORKDIR /app/apps/web
COPY apps/web/package.json apps/web/package-lock.json ./
RUN npm ci
COPY apps/web/ ./
COPY tests/fixtures/canvas/v1.json /app/tests/fixtures/canvas/v1.json
COPY packages/protocol/testdata/host-v1/ /app/packages/protocol/testdata/host-v1/
COPY packages/soft-avatars/ /app/packages/soft-avatars/
COPY packages/flat-avatars/ /app/packages/flat-avatars/
COPY packages/jelly-avatar/editor.html packages/jelly-avatar/first-pai.png /app/packages/jelly-avatar/
COPY packages/jelly-avatar/motion/ /app/packages/jelly-avatar/motion/
ARG VITE_BASE_PATH=/
ENV VITE_MODE=remote VITE_BASE_PATH=${VITE_BASE_PATH} VITE_API_BASE=/ VITE_OIDC_CLIENT_ID=skiff-client
RUN npm run build
FROM nginx:1.27.2-alpine
COPY --from=web /app/apps/web/dist /usr/share/nginx/html
COPY deploy/dev/web-nginx.conf /etc/nginx/conf.d/default.conf
