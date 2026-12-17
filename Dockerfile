# syntax=docker/dockerfile:1.7
FROM --platform=$BUILDPLATFORM golang:1.26.12-alpine3.25@sha256:d34389256c71ba781b9caf896befc399bc5327885fe91de8d3edf449a6c04b2c AS build

ARG TARGETOS
ARG TARGETARCH
RUN apk add --no-cache git=2.56.1-r0
ENV GOPRIVATE=github.com/prls-co/prls-control-plane
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=secret,id=private_module_token,required=true \
    --mount=type=cache,target=/go/pkg/mod \
    GIT_CONFIG_COUNT=1 \
    GIT_CONFIG_KEY_0=credential.https://github.com.helper \
    GIT_CONFIG_VALUE_0='!f() { if test "$1" = get; then printf "username=x-access-token\npassword=%s\n" "$(cat /run/secrets/private_module_token)"; fi; }; f' \
    go mod download
COPY . .
ARG VERSION=0.1.0
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build \
    -trimpath -buildvcs=true -ldflags="-s -w -X main.version=$VERSION" \
    -o /out/harden-llm-gateway ./cmd/harden-llm-gateway

FROM scratch
ARG VERSION=0.1.0
ARG REVISION=unknown
LABEL org.opencontainers.image.title="harden-llm-gateway" \
      org.opencontainers.image.source="https://github.com/prls-co/harden-llm" \
      org.opencontainers.image.revision="${REVISION}" \
      org.opencontainers.image.version="${VERSION}"
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/harden-llm-gateway /harden-llm-gateway
USER 65532:65532
EXPOSE 8080
HEALTHCHECK --interval=10s --timeout=3s --start-period=10s --retries=12 \
    CMD ["/harden-llm-gateway", "healthcheck"]
ENTRYPOINT ["/harden-llm-gateway"]
