FROM --platform=$BUILDPLATFORM golang:1.26.11-bookworm AS worker
ENV CGO_ENABLED=0 GOTOOLCHAIN=local GOWORK=off
WORKDIR /src/worker
COPY core/go.mod core/go.sum ../core/
COPY worker/go.mod worker/go.sum ./
RUN go mod download && go mod verify
COPY core/ ../core/
COPY worker/ ./
ARG TARGETOS TARGETARCH
RUN GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/ ./cmd/flint-worker

FROM scratch
COPY --from=worker /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=worker /out/flint-worker /flint-worker
USER 65532:65532
EXPOSE 8443
ENTRYPOINT ["/flint-worker"]
