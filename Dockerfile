ARG VERSION=dev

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
ARG VERSION
RUN test -n "$VERSION" && \
    CGO_ENABLED=0 GOOS="$TARGETOS" GOARCH="$TARGETARCH" go build -trimpath \
      -ldflags "-X github.com/dm0275/mcrun/pkg/version.version=$VERSION" -o /out/mcrun .

FROM docker:29-cli
COPY --from=backend /out/mcrun /usr/local/bin/mcrun
# Exercise the target binary on each platform before shipping the image.
ARG VERSION
RUN --network=none actual="$(mcrun version)" && test "$actual" = "Version: $VERSION"
COPY --from=frontend /src/ui/dist /opt/mcrun/ui
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s \
    CMD ["wget", "-q", "-O", "/dev/null", "http://127.0.0.1:8080/healthz"]
ENTRYPOINT ["/usr/local/bin/mcrun"]
CMD ["api", "--ui-dir", "/opt/mcrun/ui"]
