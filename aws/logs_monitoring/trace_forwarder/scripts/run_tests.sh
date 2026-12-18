#!/usr/bin/env bash

# Unless explicitly stated otherwise all files in this repository are licensed
# under the Apache License Version 2.0.
# This product includes software developed at Datadog (https://www.datadoghq.com/).
# Copyright 2021 Datadog, Inc.

# Builds Datadogpy layers for lambda functions, using Docker
set -e

# Change to the parent of the directory this script is in
cd $(dirname "$0")/..

docker buildx build --platform linux/arm64 -t datadog-go-layer . --build-arg runtime=python:3.14
docker run --rm datadog-go-layer go test -v ./...

# Exercise this build's actual C-shared artifact and shipped Python binding in
# the Lambda Python3.14 base image (AL2023). No AWS access or public networking.
artifact_dir=$(mktemp -d)
trap 'rm -rf "$artifact_dir"' EXIT
docker run --rm --volume "$artifact_dir:/out" datadog-go-layer sh -c \
    'mkdir -p /out/bin && cp bin/trace-intake.so /out/bin/ && cp connection.py /out/'
openssl req -x509 -newkey rsa:2048 -nodes -days 1 \
    -subj '/CN=localhost' -addext 'subjectAltName=DNS:localhost,DNS:trace-acceptance.invalid' \
    -keyout "$artifact_dir/key.pem" -out "$artifact_dir/cert.pem"
docker run --rm --platform linux/arm64 --network none --entrypoint python3 \
    --volume "$artifact_dir:/artifact:ro" --volume "$(pwd):/source:ro" \
    public.ecr.aws/lambda/python:3.14 /source/scripts/test_runtime.py /artifact
