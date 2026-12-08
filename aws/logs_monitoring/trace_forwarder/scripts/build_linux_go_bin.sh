#!/usr/bin/env bash

# Unless explicitly stated otherwise all files in this repository are licensed
# under the Apache License Version 2.0.
# This product includes software developed at Datadog (https://www.datadoghq.com/).
# Copyright 2021 Datadog, Inc.

# Builds Datadogpy layers for lambda functions, using Docker
set -e

# Change to the parent of the directory this script is in
cd $(dirname "$0")/..

rm -rf ./bin

# Make us of Docker or apple/container seamless
docker_build() {
    docker buildx build "${@}"
}

if command -v container >/dev/null 2>&1; then
    docker() {
        container "${@}"
    }

    docker_build() {
        container build "${@}"
    }
fi

# Install datadogpy in a docker container to avoid the mess from switching
# between different python runtimes.

# Always build, under a project-specific tag. The previous check skipped the build when any
# image matching "golang" existed (including the official golang base image, or an image
# built from an older Dockerfile), so a stale trace-intake.so could end up in a bundle.
IMAGE=datadog-trace-forwarder-build
docker_build --platform linux/arm64 -t "$IMAGE" . --no-cache --build-arg "runtime=python:3.14"

docker run --rm --platform linux/arm64 --volume "$(pwd):/root/bin" "$IMAGE" cp -r /go/src/github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring/trace_forwarder/bin /root/bin
docker run --rm --platform linux/arm64 "$IMAGE" go version /go/src/github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring/trace_forwarder/bin/trace-intake.so || true
echo "Done creating archive bin"
