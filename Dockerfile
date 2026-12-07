# The build stage runs on the host platform and cross-compiles, so multi-arch images
# (e.g. linux/amd64,linux/arm64) build without emulation.
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
ARG TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/tcm ./cmd/tcm \
 && mkdir -p /out/data

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/tcm /usr/local/bin/tcm
COPY --from=build --chown=nonroot:nonroot /out/data /data
ENV TCM_DATA_DIR=/data
VOLUME ["/data"]
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s CMD ["/usr/local/bin/tcm", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/tcm"]
