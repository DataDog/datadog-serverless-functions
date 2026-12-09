import importlib.util
import os
import shutil
import ssl
import subprocess
import sys
import tempfile
import threading
import unittest
from contextlib import contextmanager
from http.server import BaseHTTPRequestHandler, HTTPServer
from types import SimpleNamespace
from unittest.mock import MagicMock, patch

TLS_POLICY_PATH = os.path.join(
    os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "tls_policy.py"
)

# ECDHE suites with AES-CBC, which the policy retires and OpenSSL's
# defaults still offer.
CBC_TLS12_CIPHERS = (
    "ECDHE-RSA-AES128-SHA:ECDHE-RSA-AES256-SHA:"
    "ECDHE-RSA-AES128-SHA256:ECDHE-RSA-AES256-SHA384"
)

# The six TLS 1.2 suites allowed by the policy, in OpenSSL names.
POLICY_TLS12_CIPHERS = {
    "ECDHE-ECDSA-AES128-GCM-SHA256",
    "ECDHE-ECDSA-AES256-GCM-SHA384",
    "ECDHE-ECDSA-CHACHA20-POLY1305",
    "ECDHE-RSA-AES128-GCM-SHA256",
    "ECDHE-RSA-AES256-GCM-SHA384",
    "ECDHE-RSA-CHACHA20-POLY1305",
}


@contextmanager
def real_modules(*names):
    """
    Other test modules replace packages such as `requests` and `datadog` with
    MagicMocks in sys.modules. Hide a mocked package and all its submodules
    while the real package is imported and used here, then put them back.
    """
    mocked = [n for n in names if isinstance(sys.modules.get(n), MagicMock)]
    hidden = {
        key: sys.modules.pop(key)
        for key in list(sys.modules)
        if any(key == name or key.startswith(name + ".") for name in mocked)
    }
    try:
        yield
    finally:
        sys.modules.update(hidden)


@contextmanager
def stub_missing_modules(*names):
    """
    Stand in for packages from requirements.txt that the CI job does not
    install, such as requests_futures, so this module also passes on its own
    instead of relying on mocks other test modules leave in sys.modules.
    Packages that are installed, or already in sys.modules, are left alone.
    """
    stubs = {}
    for name in names:
        if name in sys.modules:
            continue
        try:
            importlib.import_module(name)
        except ImportError:
            stubs[name] = MagicMock()
    with patch.dict(sys.modules, stubs):
        yield


def load_tls_policy():
    """Load tls_policy against the real requests package."""
    with real_modules("requests"):
        spec = importlib.util.spec_from_file_location(
            "tls_policy_under_test", TLS_POLICY_PATH
        )
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
    return module


def tls12_ciphers(context):
    return {c["name"] for c in context.get_ciphers() if c["protocol"] == "TLSv1.2"}


class TestCreateDDSSLContext(unittest.TestCase):
    def setUp(self):
        self.tls_policy = load_tls_policy()
        self.context = self.tls_policy.create_dd_ssl_context()

    def test_minimum_version_is_tls_1_2(self):
        self.assertEqual(self.context.minimum_version, ssl.TLSVersion.TLSv1_2)

    def test_tls_1_2_ciphers_are_the_policy_suites(self):
        self.assertEqual(tls12_ciphers(self.context), POLICY_TLS12_CIPHERS)

    def test_ciphers_are_aead_with_ecdhe(self):
        for cipher in self.context.get_ciphers():
            with self.subTest(cipher=cipher["name"]):
                self.assertTrue(cipher["aead"])
                if cipher["protocol"] == "TLSv1.2":
                    self.assertEqual(cipher["kea"], "kx-ecdhe")

    def test_verification_can_be_disabled_per_connection(self):
        # urllib3 sets verify_mode on the context from each request's `verify`
        # argument; CERT_NONE raises if the context checks hostnames itself.
        self.assertFalse(self.context.check_hostname)
        self.context.verify_mode = ssl.CERT_REQUIRED
        self.context.verify_mode = ssl.CERT_NONE


class TestDatadogTLSAdapter(unittest.TestCase):
    def setUp(self):
        self.tls_policy = load_tls_policy()

    def test_direct_connections_use_policy_context(self):
        adapter = self.tls_policy.DatadogTLSAdapter()
        context = adapter.poolmanager.connection_pool_kw["ssl_context"]
        self.assertEqual(tls12_ciphers(context), POLICY_TLS12_CIPHERS)

    def test_proxied_connections_use_policy_context(self):
        adapter = self.tls_policy.DatadogTLSAdapter()
        manager = adapter.proxy_manager_for("http://proxy.example.com:3128")
        context = manager.connection_pool_kw["ssl_context"]
        self.assertEqual(tls12_ciphers(context), POLICY_TLS12_CIPHERS)

    def test_mount_replaces_https_adapter_and_keeps_options(self):
        with real_modules("requests"):
            import requests

            session = requests.Session()
        retries = requests.adapters.Retry(total=5)
        self.tls_policy.mount_dd_tls_adapter(
            session, max_retries=retries, pool_maxsize=20
        )
        adapter = session.get_adapter("https://api.datadoghq.com")
        self.assertIsInstance(adapter, self.tls_policy.DatadogTLSAdapter)
        self.assertIs(adapter.max_retries, retries)
        self.assertEqual(adapter._pool_maxsize, 20)

    def test_datadog_api_client_session_uses_policy_adapter(self):
        with real_modules("requests", "datadog"):
            try:
                from datadog import api
                from datadog.api.http_client import RequestClient
            except ImportError:
                self.skipTest("the datadog package is not installed")

            previous = RequestClient._session
            RequestClient._session = None
            try:
                # None would mean a private name used by tls_policy changed.
                session = self.tls_policy.use_dd_tls_for_datadog_api(api)
                self.assertIsNotNone(session)
                self.assertIs(RequestClient._session, session)
                self.assertIsInstance(
                    session.get_adapter("https://api.datadoghq.com"),
                    self.tls_policy.DatadogTLSAdapter,
                )
                self.assertIn("datadogpy", session.headers["User-Agent"])
            finally:
                RequestClient._session = previous


class TestDatadogAPIClientPrivateNamesMissing(unittest.TestCase):
    """
    use_dd_tls_for_datadog_api relies on private names of the datadog package.
    If a release renames them, the forwarder must keep running with the
    client's default TLS settings instead of failing at import.
    """

    def setUp(self):
        self.tls_policy = load_tls_policy()

    def fake_api(self, request_client=None, **http_client_attrs):
        if request_client is None:
            request_client = SimpleNamespace(
                _session=None, _session_lock=threading.Lock()
            )
        http_client_attrs.setdefault("_get_user_agent_header", lambda: "datadogpy")
        http_client = SimpleNamespace(RequestClient=request_client, **http_client_attrs)
        return SimpleNamespace(http_client=http_client, _max_retries=3)

    def assert_left_alone(self, api):
        with self.assertLogs(level="WARNING") as logs:
            self.assertIsNone(self.tls_policy.use_dd_tls_for_datadog_api(api))
        self.assertIn("Could not apply the Datadog TLS policy", logs.output[0])

    def test_complete_fake_is_configured(self):
        # Control: the fakes below differ from this one by one missing name.
        api = self.fake_api()
        session = self.tls_policy.use_dd_tls_for_datadog_api(api)
        self.assertIs(api.http_client.RequestClient._session, session)
        self.assertIsInstance(
            session.get_adapter("https://api.datadoghq.com"),
            self.tls_policy.DatadogTLSAdapter,
        )

    def test_missing_session(self):
        request_client = SimpleNamespace(_session_lock=threading.Lock())
        self.assert_left_alone(self.fake_api(request_client))
        self.assertFalse(hasattr(request_client, "_session"))

    def test_missing_session_lock(self):
        request_client = SimpleNamespace(_session=None)
        self.assert_left_alone(self.fake_api(request_client))
        self.assertIsNone(request_client._session)

    def test_missing_user_agent_header(self):
        api = self.fake_api()
        del api.http_client._get_user_agent_header
        self.assert_left_alone(api)
        self.assertIsNone(api.http_client.RequestClient._session)

    def test_missing_http_client(self):
        self.assert_left_alone(SimpleNamespace(_max_retries=3))


class TestSessionsToDatadogUsePolicy(unittest.TestCase):
    def test_logs_http_client_mounts_policy_adapter(self):
        with stub_missing_modules("requests_futures", "requests_futures.sessions"):
            from logs.datadog_http_client import DatadogHTTPClient

            client = DatadogHTTPClient(
                "example.com", 443, False, False, "apikey", MagicMock()
            )
            with (
                patch("logs.datadog_http_client.FuturesSession") as futures_session,
                patch("logs.datadog_http_client.mount_dd_tls_adapter") as mount,
            ):
                client._connect()
        mount.assert_called_once()
        self.assertIs(mount.call_args.args[0], futures_session.return_value)

    def test_api_key_validation_mounts_policy_adapter(self):
        import settings

        session = MagicMock()
        session.get.return_value.ok = True
        session.__enter__.return_value = session
        with (
            patch.object(settings, "DD_API_KEY", "1" * 32),
            patch("settings.requests.Session", return_value=session),
            patch("settings.mount_dd_tls_adapter") as mount,
        ):
            self.assertTrue(settings.is_api_key_valid())
        mount.assert_called_once()
        self.assertIs(mount.call_args.args[0], session)

    def test_delegated_auth_mounts_policy_adapter(self):
        from delegated_auth import fetch_delegated_api_key

        session = MagicMock()
        session.post.return_value.ok = True
        session.post.return_value.json.return_value = {
            "data": {"attributes": {"api_key": "k"}}
        }
        session.__enter__.return_value = session
        with (
            patch("delegated_auth.boto3.Session"),
            patch("delegated_auth.generate_auth_proof", return_value="proof"),
            patch("delegated_auth.requests.Session", return_value=session),
            patch("delegated_auth.mount_dd_tls_adapter") as mount,
        ):
            fetch_delegated_api_key("https://api.datadoghq.com", "org", "us-east-1")
        mount.assert_called_once()
        self.assertIs(mount.call_args.args[0], session)


LEAF_EXTENSIONS = """\
subjectAltName = DNS:localhost
basicConstraints = critical, CA:FALSE
keyUsage = critical, digitalSignature, keyEncipherment
extendedKeyUsage = serverAuth
subjectKeyIdentifier = hash
authorityKeyIdentifier = keyid
"""


def make_test_pki(directory):
    """Create a CA and a localhost server certificate it signs, with openssl."""

    def openssl(*args):
        subprocess.run(
            ["openssl", *args], cwd=directory, check=True, capture_output=True
        )

    with open(os.path.join(directory, "leaf.ext"), "w") as f:
        f.write(LEAF_EXTENSIONS)
    openssl(
        "req",
        "-x509",
        "-newkey",
        "rsa:2048",
        "-nodes",
        "-days",
        "2",
        "-subj",
        "/CN=forwarder test CA",
        "-keyout",
        "ca.key",
        "-out",
        "ca.pem",
        "-addext",
        "basicConstraints=critical,CA:TRUE",
        "-addext",
        "keyUsage=critical,keyCertSign,cRLSign",
    )
    openssl(
        "req",
        "-newkey",
        "rsa:2048",
        "-nodes",
        "-subj",
        "/CN=localhost",
        "-keyout",
        "leaf.key",
        "-out",
        "leaf.csr",
    )
    openssl(
        "x509",
        "-req",
        "-in",
        "leaf.csr",
        "-CA",
        "ca.pem",
        "-CAkey",
        "ca.key",
        "-set_serial",
        "1",
        "-days",
        "2",
        "-extfile",
        "leaf.ext",
        "-out",
        "leaf.pem",
    )
    return (
        os.path.join(directory, "ca.pem"),
        os.path.join(directory, "leaf.pem"),
        os.path.join(directory, "leaf.key"),
    )


class _OKHandler(BaseHTTPRequestHandler):
    def do_GET(self):
        self.server.ciphers.append(self.connection.cipher()[0])
        self.send_response(200)
        self.send_header("Content-Length", "2")
        self.end_headers()
        self.wfile.write(b"ok")

    def log_message(self, *args):
        pass


@unittest.skipIf(shutil.which("openssl") is None, "openssl is not installed")
class TestPolicyHandshakes(unittest.TestCase):
    """
    Real requests through a policy session to local TLS 1.2 servers whose
    certificate is signed by a CA made for the test. The successful verified
    request matters: a rejection alone would also pass if verification were
    broken for every request.
    """

    @classmethod
    def setUpClass(cls):
        cls.tls_policy = load_tls_policy()
        # The same requests package tls_policy was loaded with, so the
        # exceptions it raises are the ones caught here.
        cls.requests = cls.tls_policy.requests
        cls.tmp = tempfile.TemporaryDirectory()
        cls.ca, cls.cert, cls.key = make_test_pki(cls.tmp.name)

    @classmethod
    def tearDownClass(cls):
        cls.tmp.cleanup()

    def setUp(self):
        # A CA bundle from the environment would replace verify=True.
        env = patch.dict(os.environ)
        env.start()
        self.addCleanup(env.stop)
        for name in ("REQUESTS_CA_BUNDLE", "CURL_CA_BUNDLE"):
            os.environ.pop(name, None)

    def start_server(self, ciphers):
        context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        context.maximum_version = ssl.TLSVersion.TLSv1_2
        context.set_ciphers(ciphers)
        context.load_cert_chain(self.cert, self.key)
        server = HTTPServer(("127.0.0.1", 0), _OKHandler)
        server.socket = context.wrap_socket(server.socket, server_side=True)
        server.ciphers = []
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        self.addCleanup(thread.join)
        self.addCleanup(server.server_close)
        self.addCleanup(server.shutdown)
        return server, server.server_address[1]

    def session(self, policy=True):
        session = self.requests.Session()
        if policy:
            self.tls_policy.mount_dd_tls_adapter(session)
        self.addCleanup(session.close)
        return session

    def test_verified_request_succeeds_with_a_policy_suite(self):
        server, port = self.start_server(CBC_TLS12_CIPHERS + ":ECDHE+AESGCM")
        response = self.session().get(
            f"https://localhost:{port}/", verify=self.ca, timeout=10
        )
        self.assertEqual(response.status_code, 200)
        self.assertEqual(len(server.ciphers), 1)
        self.assertIn(server.ciphers[0], POLICY_TLS12_CIPHERS)

    def test_untrusted_certificate_is_rejected(self):
        _, port = self.start_server("ECDHE+AESGCM")
        with self.assertRaises(self.requests.exceptions.SSLError):
            self.session().get(f"https://localhost:{port}/", timeout=10)

    def test_hostname_mismatch_is_rejected(self):
        # The certificate names localhost only.
        _, port = self.start_server("ECDHE+AESGCM")
        with self.assertRaises(self.requests.exceptions.SSLError):
            self.session().get(f"https://127.0.0.1:{port}/", verify=self.ca, timeout=10)

    def test_verification_can_be_turned_off(self):
        # DD_SKIP_SSL_VALIDATION sends verify=False.
        _, port = self.start_server("ECDHE+AESGCM")
        response = self.session().get(
            f"https://127.0.0.1:{port}/", verify=False, timeout=10
        )
        self.assertEqual(response.status_code, 200)

    def test_cbc_only_server_is_refused(self):
        _, port = self.start_server(CBC_TLS12_CIPHERS)
        url = f"https://localhost:{port}/"
        control = self.session(policy=False).get(url, verify=self.ca, timeout=10)
        self.assertEqual(
            control.status_code,
            200,
            "the default session must connect, or the refusal proves nothing",
        )
        with self.assertRaises(self.requests.exceptions.SSLError):
            self.session().get(url, verify=self.ca, timeout=10)


if __name__ == "__main__":
    unittest.main()
