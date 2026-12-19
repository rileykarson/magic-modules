FROM golang:1.26.10-trixie@sha256:909771fef53e3dcb0950255f0c9a8b4728c3b841e61509c7b29b098de7ee02d4 AS builder

ENV GOPATH /go
ENV PATH /usr/local/go/bin:$PATH
ENV PATH $GOPATH/bin:$PATH
RUN mkdir -p "$GOPATH/src" "$GOPATH/bin" && chmod -R 1777 "$GOPATH"
WORKDIR $GOPATH

# terraform binary required by scripts/doctor during `make provider`
COPY --from=hashicorp/terraform:1.14.3@sha256:20056ea0d2706f2a944e202befa8a558dbcc5798da0b64f884b2647aab82a4ef /bin/terraform /bin/terraform

SHELL ["/bin/bash", "-c"]

ENV GO111MODULE "on"
ENV LC_ALL=C.UTF-8
ENV LANG=C.UTF-8

RUN apt-get update && apt-get install -y --no-install-recommends git openssh-client apt-transport-https ca-certificates curl netbase wget gcc make jq libjq1 unzip zip

ARG TARGETARCH=amd64
ENV BAZELISK_HOME /var/cache/bazelisk
RUN case "${TARGETARCH}" in \
      amd64) sha256="37c6c243a5a0d2cb6a16a74012c108c47ae9eb5c0455251881e66e7f393a4ce1" ;; \
      arm64) sha256="202bd85dfd6b427187ffa0cf4892dbae7796ddd37a66f69c75519260492c4aaf" ;; \
      *) echo "Unsupported TARGETARCH: ${TARGETARCH}" >&2; exit 1 ;; \
    esac && \
    curl -fsSL --retry 3 --retry-delay 2 -o /usr/local/bin/bazelisk \
      "https://github.com/bazelbuild/bazelisk/releases/download/v1.31.0/bazelisk-linux-${TARGETARCH}" && \
    echo "${sha256}  /usr/local/bin/bazelisk" | sha256sum -c - && \
    chmod +x /usr/local/bin/bazelisk && \
    ln -sf /usr/local/bin/bazelisk /usr/local/bin/bazel && \
    mkdir -p "$BAZELISK_HOME" && chmod -R 1777 "$BAZELISK_HOME"

RUN git config --global user.name "Modular Magician"
RUN git config --global user.email "magic-modules@google.com"

RUN go install golang.org/x/tools/cmd/goimports@d088b475e3360caabc032aaee1dc66351d4e729a
RUN go install github.com/github/hub@dcdf56167c38eacef96ad5ef88575e7f74f9a6f2 # v2.11.2+incompatible

# Pre-cache Go module dependencies from magic-modules
WORKDIR /app
ADD "https://raw.githubusercontent.com/GoogleCloudPlatform/magic-modules/main/mmv1/third_party/terraform/go.mod" go.mod
ADD "https://raw.githubusercontent.com/GoogleCloudPlatform/magic-modules/main/mmv1/third_party/terraform/go.sum" go.sum
RUN go mod download
ADD "https://raw.githubusercontent.com/GoogleCloudPlatform/magic-modules/main/mmv1/go.mod" go.mod
ADD "https://raw.githubusercontent.com/GoogleCloudPlatform/magic-modules/main/mmv1/go.sum" go.sum
ADD "https://raw.githubusercontent.com/GoogleCloudPlatform/magic-modules/main/.bazelversion" .bazelversion
RUN go mod download && bazel --version && rm -rf /app && chmod -R 1777 "$GOPATH" "$BAZELISK_HOME"
WORKDIR $GOPATH
