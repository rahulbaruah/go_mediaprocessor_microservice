ARG GO_IMAGE=golang:1.26.12-bookworm@sha256:a446c5af8caa4baa7ca94c57ed5c790ad749df3e5795c2fbf429c54c6488655a
ARG RUNTIME_IMAGE=debian:trixie-slim@sha256:110eb7328fd5fe79e6ffe98b9049db1d444f645f6978f5b3575aefdf998d4dea
FROM ${GO_IMAGE} AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY cmd/ ./cmd/
COPY internal/ ./internal/
RUN CGO_ENABLED=0 go build -trimpath -tags lambda.norpc \
    -ldflags="-s -w" -o /out/processor ./cmd/processor

FROM build AS test-build
RUN CGO_ENABLED=0 go test -c -o /out/media.test ./internal/media \
 && CGO_ENABLED=0 go test -c -o /out/processor.test ./internal/processor \
 && CGO_ENABLED=0 go test -c -o /out/storage.test ./internal/storage

FROM ${RUNTIME_IMAGE} AS runtime
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates util-linux \
      ffmpeg=7:7.1.6-0+deb13u1 libvips-tools=8.16.1-1+deb13u2 libvips42t64=8.16.1-1+deb13u2 \
      libwebp7=1.5.0-0.1 libx264-164=2:0.164.3108+git31e19f9-2+b1 \
 && mkdir -p /usr/share/product-media \
 && dpkg-query -W > /usr/share/product-media/packages.txt \
 && rm -rf /var/lib/apt/lists/* \
 && ffmpeg -version && ffprobe -version && vips --version \
 && command -v vipsthumbnail && command -v vipsheader && command -v prlimit
COPY --from=build --chmod=755 /out/processor /usr/local/bin/processor
USER 10001:10001
ENTRYPOINT ["/usr/local/bin/processor"]

FROM runtime AS verify
COPY --from=test-build /out/*.test /tests/
COPY contracts/ /tests/contracts/
WORKDIR /tests
RUN MEDIA_NATIVE_TEST=1 ./media.test -test.v && ./processor.test -test.v && MEDIA_NATIVE_TEST=1 ./storage.test -test.v

FROM runtime AS release
