FROM node:24-alpine AS web-builder
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
COPY design-system/ /src/design-system/
COPY skiff-operations-overlay/ /src/skiff-operations-overlay/
# Apply Skiff-only navigation and profile gateway alias to the container copy.
RUN node /src/skiff-operations-overlay/verify-overlay.mjs /src/web && npm run typecheck && npm run build
ARG SKIFF_PUBLIC_ORIGIN=https://paico.example.com
ARG WEB_PUSH_ORIGIN=$SKIFF_PUBLIC_ORIGIN/push
ARG WEB_RELEASE_ORIGIN=$SKIFF_PUBLIC_ORIGIN/release
ENV WEB_RELEASE_ORIGIN=$WEB_RELEASE_ORIGIN WEB_PUSH_ORIGIN=$WEB_PUSH_ORIGIN WEB_GATEWAY_ORIGIN=$SKIFF_PUBLIC_ORIGIN WEB_IDENTITY_ORIGIN=$SKIFF_PUBLIC_ORIGIN WEB_ACCOUNT_PUBLIC_URL=$SKIFF_PUBLIC_ORIGIN/account/ WEB_OPERATIONS_PUBLIC_URL=$SKIFF_PUBLIC_ORIGIN/skiff/operations/ WEB_PROJECT_NAME="派派协作 · PaiCo"
# Only rendered public assets enter the document root; nginx workers must
# be able to read them even when the staged source used a restrictive umask.
RUN node scripts/render.mjs /out \
    && mkdir -p /out/skiff && mv /out/operations /out/skiff/operations \
    && node /src/skiff-operations-overlay/verify-overlay.mjs /src/web /out \
    && chmod -R a+rX /out
FROM nginx:1.27.2-alpine
COPY --from=web-builder /out/ /usr/share/nginx/html/
COPY skiff-identity-web-nginx.conf /etc/nginx/conf.d/default.conf
EXPOSE 8080
HEALTHCHECK --interval=5s --timeout=3s --retries=20 CMD wget -qO- http://127.0.0.1:8080/healthz >/dev/null || exit 1
