import importlib.util
import os
import ssl
import sys
import unittest
from contextlib import contextmanager
from unittest.mock import MagicMock, patch

TLS_POLICY_PATH = os.path.join(
    os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "tls_policy.py"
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
                session = self.tls_policy.use_dd_tls_for_datadog_api(api)
                self.assertIs(RequestClient._session, session)
                self.assertIsInstance(
                    session.get_adapter("https://api.datadoghq.com"),
                    self.tls_policy.DatadogTLSAdapter,
                )
                self.assertIn("datadogpy", session.headers["User-Agent"])
            finally:
                RequestClient._session = previous


class TestSessionsToDatadogUsePolicy(unittest.TestCase):
    def test_logs_http_client_mounts_policy_adapter(self):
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


if __name__ == "__main__":
    unittest.main()
