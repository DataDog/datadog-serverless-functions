#!/usr/bin/env python3
"""Exercise the built shared library through the shipped Python binding, offline."""

import argparse
import hashlib
import http.client
import http.server
import importlib.util
import json
import os
from pathlib import Path
import platform
import select
import socket
import socketserver
import ssl
import subprocess
import sys
import threading

TRACE = json.dumps(
    [
        {
            "message": json.dumps(
                {
                    "traces": [
                        [
                            {
                                "trace_id": "75BCD15",
                                "span_id": "248B0C57D64F053",
                                "name": "local.acceptance",
                                "resource": "local.acceptance",
                                "service": "local-only",
                                "type": "web",
                                "start": 1565381107070475300,
                                "duration": 1,
                            }
                        ]
                    ]
                }
            ),
            "tags": "env:local",
        }
    ]
)


class Intake(http.server.BaseHTTPRequestHandler):
    def do_POST(self):
        body = self.rfile.read(int(self.headers["Content-Length"]))
        self.server.observed.append(
            (self.path, self.connection.version(), self.connection.cipher()[0], body)
        )
        self.send_response(200)
        self.end_headers()

    def log_message(self, *_args):
        pass


class Proxy(socketserver.StreamRequestHandler):
    def handle(self):
        request = self.rfile.readline().decode("ascii").strip()
        while self.rfile.readline() not in (b"\r\n", b"\n", b""):
            pass
        expected = (
            f"CONNECT trace-acceptance.invalid:{self.server.target_port} HTTP/1.1"
        )
        if request != expected:
            self.wfile.write(b"HTTP/1.1 403 Forbidden\r\n\r\n")
            return
        self.server.connections.append(request)
        with socket.create_connection(
            ("127.0.0.1", self.server.target_port), timeout=5
        ) as upstream:
            self.wfile.write(b"HTTP/1.1 200 Connection Established\r\n\r\n")
            self.wfile.flush()
            self.connection.settimeout(10)
            for _ in range(100):
                readable, _, _ = select.select([self.connection, upstream], [], [], 10)
                if not readable:
                    return
                for source in readable:
                    data = source.recv(65536)
                    if not data:
                        return
                    (
                        upstream if source is self.connection else self.connection
                    ).sendall(data)


class Server(socketserver.ThreadingMixIn, http.server.HTTPServer):
    daemon_threads = True


class ProxyServer(socketserver.ThreadingTCPServer):
    daemon_threads = True
    allow_reuse_address = True


def child(artifact, url, reject_untrusted):
    # Load the exact connection.py copied beside the exact freshly built .so.
    spec = importlib.util.spec_from_file_location(
        "production_connection", artifact / "connection.py"
    )
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    connection = module.TraceConnection(url, "local-test-key", False)
    try:
        connection.send_traces(TRACE)
    except Exception:
        if reject_untrusted:
            return
        raise
    assert not reject_untrusted, "untrusted server unexpectedly accepted"
    # Ensure the error return also crosses the C/Python ABI correctly.
    try:
        connection.send_traces("not-json")
    except Exception:
        return
    raise AssertionError("malformed payload unexpectedly succeeded")


def run_case(artifact, protocol, proxy_enabled, self_test, reject_untrusted=False):
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    context.minimum_version = context.maximum_version = protocol
    if protocol == ssl.TLSVersion.TLSv1_2:
        context.set_ciphers("ECDHE-RSA-AES128-SHA:@SECLEVEL=0")
    context.load_cert_chain(artifact / "cert.pem", artifact / "key.pem")
    with Server(("127.0.0.1", 0), Intake) as intake, ProxyServer(
        ("127.0.0.1", 0), Proxy
    ) as proxy:
        intake.observed = []
        intake.socket = context.wrap_socket(intake.socket, server_side=True)
        proxy.target_port = intake.server_port
        proxy.connections = []
        for server in (intake, proxy):
            threading.Thread(target=server.serve_forever, daemon=True).start()
        hostname = "trace-acceptance.invalid" if proxy_enabled else "localhost"
        url = f"https://{hostname}:{intake.server_port}"
        try:
            if self_test:
                client_context = ssl.create_default_context(
                    cafile=None if reject_untrusted else str(artifact / "cert.pem")
                )
                if protocol == ssl.TLSVersion.TLSv1_2:
                    client_context.set_ciphers("ECDHE-RSA-AES128-SHA:@SECLEVEL=0")
                if proxy_enabled:
                    client = http.client.HTTPSConnection(
                        "127.0.0.1",
                        proxy.server_address[1],
                        context=client_context,
                        timeout=5,
                    )
                    client.set_tunnel(hostname, intake.server_port)
                else:
                    client = http.client.HTTPSConnection(
                        hostname, intake.server_port, context=client_context, timeout=5
                    )
                try:
                    client.request("POST", "/api/v0.2/traces", b"harness-self-test")
                except ssl.SSLCertVerificationError:
                    assert reject_untrusted
                    assert not intake.observed
                    print(
                        "PASS untrusted local certificate rejected (harness only)",
                        flush=True,
                    )
                    return
                assert client.getresponse().status == 200
                client.close()
            else:
                env = {
                    k: v
                    for k, v in os.environ.items()
                    if k.lower()
                    not in ("http_proxy", "https_proxy", "all_proxy", "no_proxy")
                }
                env["SSL_CERT_FILE"] = str(
                    artifact
                    / ("not-a-trusted-cert" if reject_untrusted else "cert.pem")
                )
                if proxy_enabled:
                    env["HTTPS_PROXY"] = f"http://127.0.0.1:{proxy.server_address[1]}"
                command = [sys.executable, __file__, str(artifact), "--child", url]
                if reject_untrusted:
                    command.append("--reject-untrusted")
                subprocess.run(command, env=env, check=True, timeout=30)
            if reject_untrusted:
                assert not intake.observed
                print("PASS untrusted local certificate rejected", flush=True)
                return
            assert len(intake.observed) == 1, intake.observed
            path, version, cipher, body = intake.observed[0]
            assert path == "/api/v0.2/traces" and body
            assert version == (
                "TLSv1.2" if protocol == ssl.TLSVersion.TLSv1_2 else "TLSv1.3"
            ), version
            if protocol == ssl.TLSVersion.TLSv1_2:
                assert cipher == "ECDHE-RSA-AES128-SHA", cipher
            assert bool(proxy.connections) == proxy_enabled
            print(f"PASS {version} proxy={proxy_enabled} cipher={cipher}", flush=True)
        finally:
            proxy.shutdown()
            intake.shutdown()


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("artifact", type=Path)
    parser.add_argument("--child")
    parser.add_argument("--reject-untrusted", action="store_true")
    parser.add_argument(
        "--self-test",
        action="store_true",
        help="Test only local intake/proxy harness using Python; does not load Go",
    )
    args = parser.parse_args()
    artifact = args.artifact.resolve()
    if args.child:
        child(artifact, args.child, args.reject_untrusted)
    else:
        if not args.self_test:
            assert (artifact / "bin/trace-intake.so").is_file()
            assert (artifact / "connection.py").is_file()
            print(
                "Artifact SHA256:",
                hashlib.sha256(
                    (artifact / "bin/trace-intake.so").read_bytes()
                ).hexdigest(),
                flush=True,
            )
            print(
                "Runtime:",
                platform.python_version(),
                platform.machine(),
                platform.libc_ver(),
                flush=True,
            )
        for version in (ssl.TLSVersion.TLSv1_2, ssl.TLSVersion.TLSv1_3):
            for use_proxy in (False, True):
                run_case(artifact, version, use_proxy, args.self_test)
        run_case(
            artifact,
            ssl.TLSVersion.TLSv1_3,
            False,
            args.self_test,
            reject_untrusted=True,
        )
