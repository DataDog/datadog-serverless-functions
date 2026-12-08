FROM golang:1.27-trixie
ARG runtime

# The trace forwarder still uses dep (Gopkg.toml / Gopkg.lock), so build in GOPATH mode.
ENV GO111MODULE=off

# dep is archived. `go install dep@v0.5.4` resolves newer, incompatible dependencies,
# so build the v0.5.4 tag (pinned to its commit) from source with its own vendored dependencies.
RUN git clone --branch v0.5.4 https://github.com/golang/dep.git /go/src/github.com/golang/dep \
    && cd /go/src/github.com/golang/dep \
    && git checkout --quiet 1f7c19e5f52f49ffb9f956f64c010be14683468b \
    && go install ./cmd/dep

# Install dependencies
COPY . /go/src/github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring/trace_forwarder/
WORKDIR /go/src/github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring/trace_forwarder/
ENV GOOS=linux
ENV GOARCH=arm64
RUN dep ensure

# Build the go binary

RUN make

# The .so is loaded into the Lambda python runtime (Amazon Linux 2023, glibc 2.34), and a
# failure to load it stops all log forwarding. Fail the build if it needs a newer glibc.
RUN max=$(readelf -V bin/trace-intake.so | grep -o 'GLIBC_[0-9.]*' | sed 's/GLIBC_//' | sort -uV | tail -1) \
    && echo "trace-intake.so needs glibc ${max}" \
    && [ "$(printf '%s\n' "$max" 2.34 | sort -V | tail -1)" = "2.34" ]
