# syntax=docker/dockerfile:1
# Craftarr v2 : image finale = un binaire statique sur distroless (pas de shell, pas de nginx).

# 1. Interface (SolidJS + Vite), pré-compressée en brotli/gzip
FROM node:22-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# 2. Binaire Go (pur Go, sans cgo : SQLite via modernc.org/sqlite)
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY web/embed.go ./web/
COPY web/src/i18n/server.en.json ./web/src/i18n/
COPY --from=web /src/web/dist ./web/dist
ARG VERSION=2.0.0
RUN CGO_ENABLED=0 go build -trimpath \
      -ldflags "-s -w -X github.com/craftarr/craftarr/v2/internal/api.Version=${VERSION}" \
      -o /out/craftarr ./cmd/craftarr \
 && mkdir -p /out/data

# 3. restic (binaire statique officiel), pour les sauvegardes
FROM restic/restic:0.18.1 AS restic

# 4. Image finale
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/craftarr /craftarr
COPY --from=restic /usr/bin/restic /restic
COPY --from=build --chown=65532:65532 /out/data /data
ENV CRAFTARR_DATA=/data \
    CRAFTARR_RESTIC=/restic \
    CRAFTARR_ADDR=:8080
EXPOSE 8080
USER 65532:65532
# sonde intégrée au binaire : ni wget ni curl dans l'image
HEALTHCHECK --interval=15s --timeout=5s --start-period=5s --retries=3 CMD ["/craftarr", "healthcheck"]
ENTRYPOINT ["/craftarr"]
CMD ["serve"]
