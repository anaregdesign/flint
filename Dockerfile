FROM --platform=$BUILDPLATFORM oven/bun:1.3.14 AS bun
FROM --platform=$BUILDPLATFORM node:24-bookworm-slim AS ui
COPY --from=bun /usr/local/bin/bun /usr/local/bin/bun
WORKDIR /src
COPY web/package.json web/bun.lock ./
RUN --mount=type=secret,id=npmrc,target=/src/.npmrc bun install --frozen-lockfile
COPY web/ ./
RUN bun run build

FROM --platform=$BUILDPLATFORM golang:1.26.11-bookworm AS server
ENV CGO_ENABLED=0 GOTOOLCHAIN=local GOWORK=off
WORKDIR /src/server
COPY core/go.mod core/go.sum ../core/
COPY server/go.mod server/go.sum ./
RUN go mod download && go mod verify
COPY core/ ../core/
COPY server/ ./
ARG TARGETOS TARGETARCH
RUN GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/ ./cmd/flint ./cmd/flint-init ./cmd/flint-checkpoint

FROM scratch
COPY --from=server /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=server /out/flint /flint
COPY --from=server /out/flint-init /flint-init
COPY --from=server /out/flint-checkpoint /flint-checkpoint
COPY --from=ui /src/build/client /web
USER 65532:65532
EXPOSE 8443
ENTRYPOINT ["/flint"]
