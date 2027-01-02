# Stage 1: Build frontend assets
FROM node:24-alpine AS web-builder
WORKDIR /app/web
COPY web/package.json web/package-lock.json* ./
RUN if [ -f package-lock.json ]; then npm ci; else npm install; fi
COPY web/ ./
RUN npm run build

# Stage 2: Build static Go binary with embedded web/dist
FROM golang:1.25-alpine AS go-builder
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . ./
COPY --from=web-builder /app/web/dist ./web/dist
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server

# Stage 3: Minimal runtime image
FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata su-exec \
    && adduser -D -u 10001 app \
    && mkdir -p /data \
    && chown -R app:app /data

WORKDIR /app
COPY --from=go-builder /out/server /app/server
COPY docker-entrypoint.sh /app/docker-entrypoint.sh
# The binary embeds these fonts for link preview images; the OFL requires shipping their licences.
COPY internal/linkpreview/fonts/OFL-InstrumentSerif.txt internal/linkpreview/fonts/OFL-Inter.txt /app/licenses/fonts/

# No USER here: the entrypoint needs root to fix volume ownership, then runs the
# server as app (UID 10001).
ENV PORT=8080 \
    DB_PATH=/data/split.db \
    APP_ENV=production

EXPOSE 8080
ENTRYPOINT ["/app/docker-entrypoint.sh"]
CMD ["/app/server"]
