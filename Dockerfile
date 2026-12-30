# syntax=docker/dockerfile:1

# The web app and the Go program are built on the build machine's own platform, so building for
# another one needs no emulation for them.
FROM --platform=$BUILDPLATFORM node:24-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
ARG TARGETOS TARGETARCH TARGETVARIANT VERSION=dev
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH GOARM=${TARGETVARIANT#v} \
    go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /yamusi ./cmd/yamusi

FROM alpine:3.25
# tzdata is for schedules, which run in local time. Set TZ to choose the time zone.
RUN apk add --no-cache ca-certificates ffmpeg tzdata \
    && adduser -D -H -u 1000 yamusi \
    && install -d -o yamusi -g yamusi /data /music
COPY --from=build /yamusi /usr/local/bin/yamusi
COPY LICENSE /usr/share/licenses/yamusi/LICENSE

ENV YAMUSI_DATA_DIR=/data \
    YAMUSI_MUSIC_DIRS=/music
# User and group 1000. To read music that only another user may read, run the container with that
# user's ID, and let it own the data directory.
USER 1000:1000
VOLUME /data
# HTTP, HTTPS if configured, and events from receivers. Host networking ignores these, but finding
# receivers doesn't work without it.
EXPOSE 8480/tcp 8443/tcp 41100/udp
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s CMD ["yamusi", "healthcheck"]
ENTRYPOINT ["yamusi"]
CMD ["serve"]
