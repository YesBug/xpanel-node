ARG GO_BASE_IMAGE=golang:1.26-alpine
ARG RUNTIME_BASE_IMAGE=alpine:3.20
FROM --platform=$BUILDPLATFORM ${GO_BASE_IMAGE} AS builder
RUN apk add --no-cache git patch
WORKDIR /src
COPY go.mod go.sum ./
COPY patches/ /tmp/patches/
RUN set -eu; \
    go mod download github.com/xtls/reality github.com/metacubex/utls github.com/xtls/xray-core github.com/sagernet/sing-box github.com/sagernet/sing-quic; \
    reality_dir="$(go list -m -f '{{.Dir}}' github.com/xtls/reality)"; \
    utls_dir="$(go list -m -f '{{.Dir}}' github.com/metacubex/utls)"; \
    xray_dir="$(go list -m -f '{{.Dir}}' github.com/xtls/xray-core)"; \
    sing_box_dir="$(go list -m -f '{{.Dir}}' github.com/sagernet/sing-box)"; \
    sing_quic_dir="$(go list -m -f '{{.Dir}}' github.com/sagernet/sing-quic)"; \
    mkdir -p /patched/reality /patched/utls /patched/xray /patched/sing-box /patched/sing-quic; \
    cp -a "${reality_dir}/." /patched/reality/; \
    cp -a "${utls_dir}/." /patched/utls/; \
    cp -a "${xray_dir}/." /patched/xray/; \
    cp -a "${sing_box_dir}/." /patched/sing-box/; \
    cp -a "${sing_quic_dir}/." /patched/sing-quic/; \
    chmod -R u+w /patched; \
    patch -d /patched/reality -p1 < /tmp/patches/xtls-reality-record-limit.patch; \
    patch -d /patched/utls -p1 < /tmp/patches/metacubex-utls-reality-record-limit.patch; \
    patch -d /patched/xray -p1 < /tmp/patches/xray-dispatch-link-bandwidth.patch; \
    patch -d /patched/xray -p1 < /tmp/patches/xray-shared-bandwidth.patch; \
    patch -d /patched/xray -p1 < /tmp/patches/xray-concurrent-traffic-counter.patch; \
    patch -d /patched/xray -p1 < /tmp/patches/xray-accepted-traffic.patch; \
    patch -d /patched/xray -p1 < /tmp/patches/xray-hysteria2-client-bandwidth-policy.patch; \
    patch -d /patched/xray -p1 < /tmp/patches/xray-hysteria-authenticated-traffic.patch; \
    patch -d /patched/xray -p1 < /tmp/patches/xray-application-traffic-totals.patch; \
    patch -d /patched/sing-box -p1 < /tmp/patches/sing-box-quic-session-users.patch; \
    patch -d /patched/sing-quic -p1 < /tmp/patches/sing-quic-user-synchronization.patch; \
    go mod edit \
      -replace=github.com/xtls/reality=/patched/reality \
      -replace=github.com/metacubex/utls=/patched/utls \
      -replace=github.com/sagernet/sing-box=/patched/sing-box \
      -replace=github.com/sagernet/sing-quic=/patched/sing-quic \
      -replace=github.com/xtls/xray-core=/patched/xray

COPY cmd/ cmd/
COPY internal/ internal/
RUN go test -mod=mod ./... github.com/xtls/xray-core/app/dispatcher github.com/xtls/xray-core/features/stats github.com/xtls/xray-core/proxy/hysteria

ARG VERSION=dev
ARG TARGETOS
ARG TARGETARCH

RUN mkdir -p /out \
    && CGO_ENABLED=0 GOOS="${TARGETOS}" GOARCH="${TARGETARCH}" go build -mod=mod \
    -ldflags "-s -w -X main.version=${VERSION} -X main.buildTime=$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
    -tags "with_quic with_utls with_wireguard with_clash_api" \
    -o /out/xpanel-node ./cmd/xpanel-node

FROM ${RUNTIME_BASE_IMAGE}

RUN apk add --no-cache ca-certificates tzdata \
    && mkdir -p /etc/xboard-node
RUN ln -s /etc/xboard-node /etc/xpanel-node \
    && ln -s xpanel-node /usr/local/bin/xboard-node

COPY --from=builder /out/xpanel-node /usr/local/bin/xpanel-node

WORKDIR /etc/xpanel-node

ENTRYPOINT ["xpanel-node"]
CMD ["-c", "/etc/xpanel-node/config.yml"]
