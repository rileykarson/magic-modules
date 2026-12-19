# Stage 1: Download go module cache for builds
FROM golang:1.26.10-trixie@sha256:909771fef53e3dcb0950255f0c9a8b4728c3b841e61509c7b29b098de7ee02d4 AS builder
ENV GOCACHE=/go/cache

RUN apt-get update && apt-get install -y unzip
WORKDIR /app1
# Add the source code and build
ADD "https://github.com/GoogleCloudPlatform/magic-modules/archive/refs/heads/main.zip" source.zip
RUN unzip source.zip && rm source.zip
WORKDIR /app1/magic-modules-main/.ci/magician
# Build the binary (we won't use it in the final image, but it's cached)
RUN go build -o /dev/null .

WORKDIR /app1/magic-modules-main/mmv1/third_party/terraform
RUN go mod download

WORKDIR /app1/magic-modules-main/tools/diff-processor
RUN go mod download

# Stage 2: Creating the final image
FROM golang:1.26.10-trixie@sha256:909771fef53e3dcb0950255f0c9a8b4728c3b841e61509c7b29b098de7ee02d4
SHELL ["/bin/bash", "-c"]
ENV GOCACHE=/go/cache

RUN apt-get update && \
    apt-get install -y git jq unzip zip parallel apt-transport-https ca-certificates gnupg curl && \
    echo "deb [signed-by=/usr/share/keyrings/cloud.google.gpg] https://packages.cloud.google.com/apt cloud-sdk main" | tee -a /etc/apt/sources.list.d/google-cloud-sdk.list && \
    curl https://packages.cloud.google.com/apt/doc/apt-key.gpg | gpg --dearmor -o /usr/share/keyrings/cloud.google.gpg && \
    apt-get update -y && \
    apt-get install google-cloud-cli -y && \
    apt-get clean && \
    rm -rf /var/lib/apt/lists/*

COPY --from=hashicorp/terraform:1.14.3@sha256:20056ea0d2706f2a944e202befa8a558dbcc5798da0b64f884b2647aab82a4ef /bin/terraform /bin/terraform

ARG TARGETARCH=amd64
ENV BAZELISK_HOME=/var/cache/bazelisk
COPY --from=builder /app1/magic-modules-main/.bazelversion /tmp/.bazelversion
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
    mkdir -p "$BAZELISK_HOME" && \
    (cd /tmp && bazel --version) && \
    rm -f /tmp/.bazelversion && \
    chmod -R 1777 "$BAZELISK_HOME"

# Copy Go dependencies and Go build cache
COPY --from=builder /go/pkg/mod /go/pkg/mod
COPY --from=builder /go/cache /go/cache
