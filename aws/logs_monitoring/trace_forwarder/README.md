# Datadog Trace Forwarder

Shared libary for submitting traces to trace intake.
Features include:

-   Tools for building AWS Lambda Layer from library
-   Trace obfuscation, (using logic from datadog-agent)
-   Submits Stats/Transcations for traces
-   Python bindings

```python
from trace_forwarder.connection import TraceConnection
conn = TraceConnection("datadoghq.com", "my_api_key")
conn.send("""
{
  "traces": [
    [
      {
        "trace_id": "75BCD15",
        "span_id": "248B0C57D64F053",
        "parent_id": "B853ABB94CFE745C",
        "name": "aws.lambda",
        "type": "web",
        "resource": "aws.lambda",
        "error": 0,
        "meta": {
          "language": "javascript",
          "http.url": "https://www.google.com?api_key=12AB45DEWF"
        },
        "metrics": {
          "_sample_rate": 1,
          "_sampling_priority_v1": 2
        },
        "start": 1565381107070475300,
        "duration": 539684570,
        "service": "node"
      }
    ]
  ]
}
""")
```

## Requirements

-   docker (the release build uses Go 1.27 and dep v0.5.4 inside the image, see `Dockerfile`)
-   for a native build: dep and Go, in GOPATH mode (`GO111MODULE=off`). The locked `golang.org/x/sys` doesn't compile for macOS on current Go, so use the docker build there.

## Building Go Binary

```bash
dep ensure
make
```

Output is saved to bin, and the shared library will be compatible with your local environment. If you want to build a linux compatible binary, you will need to use docker, (setting GOOS/GOARCH enviornment variable doesn't work for shared libraries).

```bash
./scripts/build_linux_go_bin.sh
```

## TLS compatibility during the Go upgrade

The client preserves Go 1.12's TLS 1.0 minimum and sixteen default TLS 1.2-or-earlier
cipher suites while the newer toolchain adds TLS 1.3. In particular, static-RSA,
CBC and 3DES offers remain available for existing TLS-intercepting proxies. They
are compatibility fallbacks, not a recommendation for new servers. Removing any
of them requires a separate policy change with client-usage evidence.
The baseline list comes from [Go 1.12's default suites](https://github.com/golang/go/blob/go1.12/src/crypto/tls/cipher_suites.go);
its default-off RC4 and CBC-SHA256 suites are not enabled.

This GOPATH build uses Go 1.20-compatible GODEBUG defaults, so it does **not**
enable hybrid PQ by default. `GODEBUG=tlsmlkem=0` remains an opt-out if an operator
explicitly enables PQ with `tlsmlkem=1`. No explicit curve list overrides Go's
group handling. The tests prove all four old classical groups and both SHA-1
handshake signature options still negotiate. Certificate verification stays on.

This is protocol/cipher compatibility, not a guarantee that all Go 1.12 behavior
is preserved: Go's certificate validation and other runtime behavior have
changed. The Linux c-shared artifact and its real Lambda runtime loading still
need integration validation; a successful request to modern intake alone does
not test a customer's TLS proxy. This is not a FIPS build or FIPS validation.

The actual HTTP-client boundary can be tested without downloading legacy dep
dependencies (Go 1.27):

```bash
cd internal/apm
GO111MODULE=off go test -race http_client.go http_client_test.go
```

The tests establish real verified local handshakes for every old default suite,
TLS 1.0/1.1/1.2, all old groups and SHA-1 handshake signatures, plus TLS 1.3.
Separate subprocesses check the compiled default, explicit PQ opt-out and a real
hybrid-only handshake with explicit opt-in. They do not contact public endpoints
or capture customer traffic.

The existing Trace forwarder CI job also copies its freshly built `trace-intake.so`
and shipped `connection.py` into the Lambda Python 3.14 / AL2023 base image. With
external networking disabled it loads the actual shared library, configures it,
forwards a synthetic trace to a locally trusted TLS endpoint and verifies the
error return for malformed input. The local server verifies TLS 1.3 and retained
TLS 1.2 ECDHE-RSA AES-128-CBC, each directly and through an HTTP CONNECT proxy.
This stage is fail-fast, unlike the separate non-gating AWS integration job.
It requires a successful CI run to establish artifact/runtime acceptance; the
test's presence or its Python-only `--self-test` does not establish that result.
It does not cover deployed Lambda initialization, HTTPS inspection proxies or PQ
middlebox compatibility, and does not change the PQ default or remove TLS options.
