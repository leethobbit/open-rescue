# Two-stage build: static Go binary on a distroless base. No CGo (pure-Go SQLite).
FROM golang:1.25-alpine AS build
# git lets `go build` embed the commit hash shown in the UI (internal/version).
RUN apk add --no-cache git && git config --global --add safe.directory /src
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY . .
RUN CGO_ENABLED=0 GOTOOLCHAIN=local go build -buildvcs=true -trimpath -ldflags="-s -w" -o /out/openrescue ./cmd/openrescue \
 && mkdir -p /out/data

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/openrescue /openrescue
# Owned by nonroot so a fresh named volume inherits writable ownership.
COPY --from=build --chown=65532:65532 /out/data /data
ENV OPENRESCUE_ADDR=:8080 \
    OPENRESCUE_DATA=/data
VOLUME ["/data"]
EXPOSE 8080
USER nonroot:nonroot
HEALTHCHECK --interval=30s --timeout=5s --retries=3 CMD ["/openrescue", "-healthcheck"]
ENTRYPOINT ["/openrescue"]
