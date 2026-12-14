# Build the embedded frontend and Go server from the locked sources.
FROM --platform=$BUILDPLATFORM node:24-bookworm-slim AS frontend
WORKDIR /src/web
RUN npm install --global pnpm@11.25.0 --force
COPY web/package.json web/pnpm-workspace.yaml web/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm build
FROM --platform=$BUILDPLATFORM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum VERSION version.go ./
RUN go mod download
COPY cmd/singgather ./cmd/singgather
COPY internal/engine ./internal/engine
COPY web/embed.go ./web/
COPY --from=frontend /src/web/dist ./web/dist
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=linux GOARCH=$TARGETARCH go build -trimpath -ldflags='-s -w' -o /sg-server ./cmd/singgather
FROM ghcr.io/sagernet/sing-box:v1.14.9 AS core
FROM alpine:3.22
WORKDIR /app
COPY --from=core /usr/local/bin/sing-box /usr/local/bin/sing-box
COPY --from=build /sg-server /usr/local/bin/sg-server
ENV SG_DATA=/app/data
ENTRYPOINT ["sg-server"]
