FROM --platform=$BUILDPLATFORM node:24-alpine AS frontend
WORKDIR /src/ui
COPY ui/package.json ui/package-lock.json ./
RUN npm ci
COPY ui/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine AS backend
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY main.go ./
COPY cmd/ cmd/
COPY pkg/ pkg/
COPY utils/ utils/
COPY build.gradle.kts scripts/docker-release-tag.sh ./
RUN set -eu; \
    sh docker-release-tag.sh > /tmp/release-tag; \
    [ "$(wc -l < /tmp/release-tag)" -eq 1 ] || { echo "Expected one numeric Gradle release version" >&2; exit 1; }; \
    tag=$(cat /tmp/release-tag); \
    version=${tag#v}; \
    CGO_ENABLED=0 GOOS="$TARGETOS" GOARCH="$TARGETARCH" go build -trimpath \
      -ldflags "-X github.com/dm0275/mcrun/pkg/version.version=$version" -o /out/mcrun .; \
    printf 'Version: %s\n' "$version" > /out/expected-version

FROM docker:29-cli
COPY --from=backend /out/mcrun /usr/local/bin/mcrun
# Exercise the target binary on each platform before shipping the image.
RUN --network=none --mount=from=backend,source=/out/expected-version,target=/tmp/expected-version \
    set -o pipefail && mcrun version | diff - /tmp/expected-version
COPY --from=frontend /src/ui/dist /opt/mcrun/ui
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s \
    CMD ["wget", "-q", "-O", "/dev/null", "http://127.0.0.1:8080/healthz"]
ENTRYPOINT ["/usr/local/bin/mcrun"]
CMD ["api", "--ui-dir", "/opt/mcrun/ui"]
