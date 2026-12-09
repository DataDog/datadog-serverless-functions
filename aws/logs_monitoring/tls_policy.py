# Unless explicitly stated otherwise all files in this repository are licensed
# under the Apache License Version 2.0.
# This product includes software developed at Datadog (https://www.datadoghq.com/).
# Copyright 2026 Datadog, Inc.

import logging
import os
import ssl

import requests
from urllib3.util.ssl_ import create_urllib3_context

logger = logging.getLogger()
logger.setLevel(logging.getLevelName(os.environ.get("DD_LOG_LEVEL", "INFO").upper()))

# Datadog's TLS policy: TLS 1.2 or later and, for TLS 1.2, only ECDHE key
# exchange with an AEAD cipher (AES-GCM or ChaCha20-Poly1305). TLS 1.3 suites
# are all AEAD and are not affected by this string.
DD_TLS_CIPHERS = "ECDHE+AESGCM:ECDHE+CHACHA20"
DD_TLS_MINIMUM_VERSION = ssl.TLSVersion.TLSv1_2


def create_dd_ssl_context():
    """
    Return an SSLContext for connections to Datadog that offers only the
    policy's cipher suites.

    Certificate verification still follows the `verify` argument of each
    request, which keeps DD_SKIP_SSL_VALIDATION working as before: for every
    connection urllib3 sets the context's verify mode, loads the CA bundle
    requests gives it, and matches the hostname itself. The context is created
    with CERT_NONE only so that `check_hostname` starts off; with it on,
    urllib3 could not switch verification off for `verify=False`.
    """
    return create_urllib3_context(
        ssl_minimum_version=DD_TLS_MINIMUM_VERSION,
        cert_reqs=ssl.CERT_NONE,
        ciphers=DD_TLS_CIPHERS,
    )


class DatadogTLSAdapter(requests.adapters.HTTPAdapter):
    """HTTPAdapter whose HTTPS connections, direct or through a proxy, use the policy's TLS settings."""

    def init_poolmanager(self, *args, **kwargs):
        kwargs.setdefault("ssl_context", create_dd_ssl_context())
        return super().init_poolmanager(*args, **kwargs)

    def proxy_manager_for(self, proxy, **proxy_kwargs):
        # The context applies to the TLS session with Datadog tunnelled through
        # the proxy, not to the connection with the proxy itself.
        proxy_kwargs.setdefault("ssl_context", create_dd_ssl_context())
        return super().proxy_manager_for(proxy, **proxy_kwargs)


def mount_dd_tls_adapter(session, **adapter_kwargs):
    """Route the session's HTTPS requests through a DatadogTLSAdapter."""
    session.mount("https://", DatadogTLSAdapter(**adapter_kwargs))
    return session


def use_dd_tls_for_datadog_api(api):
    """
    Make the `datadog` package's API client (`api` is `datadog.api`), which
    sends the forwarder's metrics, connect with the policy's TLS settings.

    The client keeps one requests.Session per process and creates it on the
    first call; this installs the session up front, configured as the client
    would configure it, plus the TLS adapter.

    This relies on private names of the `datadog` package. If they have
    changed, it logs a warning and leaves the client as it is, so it keeps
    Python's default TLS settings, instead of stopping the forwarder. Returns
    the session, or None when it could not be configured.
    """
    try:
        http_client = api.http_client
        request_client = http_client.RequestClient
        session_lock = request_client._session_lock
        get_user_agent_header = http_client._get_user_agent_header
        max_retries = api._max_retries
        with session_lock:
            session = request_client._session
            if session is None:
                session = requests.Session()
                session.headers.update({"User-Agent": get_user_agent_header()})
            mount_dd_tls_adapter(session, max_retries=max_retries)
            request_client._session = session
        return session
    except Exception as e:
        logger.warning(
            "Could not apply the Datadog TLS policy to the datadog API client, "
            "which keeps Python's default TLS settings: %r",
            e,
        )
        return None
