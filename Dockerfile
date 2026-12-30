# syntax=docker/dockerfile:1

# The web app and the Go program are built on the build machine's own platform, so building for
# another one needs no emulation for them.
FROM --platform=$BUILDPLATFORM node:24-alpine AS web-build
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

# Releases replace this stage with the web app that is in the other downloads. See scripts/release.
FROM scratch AS web
COPY --from=web-build /src/web/dist /

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web / ./web/dist
ARG TARGETOS TARGETARCH TARGETVARIANT VERSION=dev
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH GOARM=${TARGETVARIANT#v} \
    go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /yamusi ./cmd/yamusi

FROM alpine:3.25
# tzdata is for schedules, which run in local time. Set TZ to choose the time zone.
#
# A new volume gets the permissions of /data. Any user may write there, so that the container can
# run as another one from the start.
RUN apk add --no-cache ca-certificates ffmpeg tzdata \
    && adduser -D -H -u 1000 yamusi \
    && install -d -m 0777 -o yamusi -g yamusi /data \
    && install -d -o yamusi -g yamusi /music
COPY LICENSE THIRD_PARTY_NOTICES.txt /usr/share/licenses/yamusi/
COPY --from=build /yamusi /usr/local/bin/yamusi

# SQLite sorts big lists in files. In /data, that also works with a read-only root file system.
ENV YAMUSI_DATA_DIR=/data \
    YAMUSI_MUSIC_DIRS=/music \
    SQLITE_TMPDIR=/data
# User and group 1000. To read music that only another user may read, run the container with that
# user's ID, and let it own the data directory.
USER 1000:1000
VOLUME /data
# HTTP, HTTPS if configured, and events from receivers. Host networking ignores these, but finding
# receivers doesn't work without it.
EXPOSE 8480/tcp 8443/tcp 41100/udp
# This reads the same environment variables as the server, so it follows a changed address. HTTP is
# always on, also with HTTPS.
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s CMD ["yamusi", "healthcheck"]
ENTRYPOINT ["yamusi"]
CMD ["serve"]

# At the end, because they change with every build.
ARG VERSION=dev REVISION=
LABEL org.opencontainers.image.title="yamusi" \
      org.opencontainers.image.description="Self-hosted MusicCast server and controller" \
      org.opencontainers.image.source="https://github.com/ethanpil/yamusi" \
      org.opencontainers.image.licenses="MIT" \
      org.opencontainers.image.version="$VERSION" \
      org.opencontainers.image.revision="$REVISION"
