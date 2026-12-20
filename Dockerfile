# hop-server als Container-Image (statisches Go-Binary auf distroless).
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
ARG TARGETOS TARGETARCH TARGETVARIANT
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN GOARM="${TARGETVARIANT#v}" CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X github.com/syncip/hop/internal/version.Version=${VERSION}" \
    -o /out/hop-server ./cmd/hop-server \
 && mkdir -p /out/data

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/hop-server /usr/local/bin/hop-server
COPY --from=build --chown=65532:65532 /out/data /data
ENV HOP_LISTEN=:7420 \
    HOP_DATA=/data
VOLUME /data
EXPOSE 7420
USER 65532:65532
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s CMD ["/usr/local/bin/hop-server", "health"]
ENTRYPOINT ["/usr/local/bin/hop-server"]
CMD ["serve"]
