FROM --platform=$BUILDPLATFORM golang:1.26-bookworm AS build

ARG TARGETOS
ARG TARGETARCH
ARG KUBECTL_VERSION=v1.36.0
WORKDIR /src

RUN set -eu; \
    mkdir -p /out; \
    url="https://dl.k8s.io/release/${KUBECTL_VERSION}/bin/${TARGETOS}/${TARGETARCH}/kubectl"; \
    curl --fail --silent --show-error --location --retry 3 --output /out/kubectl "$url"; \
    curl --fail --silent --show-error --location --retry 3 --output /out/kubectl.sha256 "$url.sha256"; \
    hash="$(cat /out/kubectl.sha256)"; \
    printf '%s  %s\n' "$hash" /out/kubectl | sha256sum --check; \
    chmod 0755 /out/kubectl

COPY go.mod main.go autopsy.go ./
COPY web/ ./web/
RUN CGO_ENABLED=0 GOOS="$TARGETOS" GOARCH="$TARGETARCH" \
    go build -trimpath -o /out/pod-autopsy .

FROM alpine:3.23
LABEL org.opencontainers.image.source="https://github.com/devopsthrones/pod-autopsy"
RUN apk add --no-cache ca-certificates \
    && addgroup -S -g 10001 autopsy \
    && adduser -S -u 10001 -G autopsy -h /home/autopsy autopsy
COPY --from=build /out/pod-autopsy /out/kubectl /usr/local/bin/
ENV HOME=/home/autopsy POD_AUTOPSY_CONTAINER=1
USER 10001:10001
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/pod-autopsy"]
