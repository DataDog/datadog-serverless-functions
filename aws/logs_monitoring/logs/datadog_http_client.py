# Unless explicitly stated otherwise all files in this repository are licensed
# under the Apache License Version 2.0.
# This product includes software developed at Datadog (https://www.datadoghq.com/).
# Copyright 2021 Datadog, Inc.


import logging
import os

from requests.adapters import DEFAULT_POOLSIZE
from requests_futures.sessions import FuturesSession

from logs.exceptions import RetriableException, ScrubbingException
from logs.helpers import compress_logs
from settings import (
    DD_COMPRESSION_LEVEL,
    DD_FORWARDER_VERSION,
    DD_MAX_WORKERS,
    DD_USE_COMPRESSION,
    get_enrich_cloudwatch_tags,
    get_enrich_s3_tags,
)
from tls_policy import mount_dd_tls_adapter

logger = logging.getLogger()
logger.setLevel(logging.getLevelName(os.environ.get("DD_LOG_LEVEL", "INFO").upper()))


def get_dd_storage_tag_header():
    storage_tag = ""

    if get_enrich_s3_tags():
        storage_tag += "s3"

    if get_enrich_cloudwatch_tags():
        if storage_tag != "":
            storage_tag += ","
        storage_tag += "cloudwatch"

    return storage_tag


class DatadogHTTPClient(object):
    """
    Client that sends a batch of logs over HTTP.
    """

    _POST = "POST"
    if DD_USE_COMPRESSION:
        _HEADERS = {"Content-type": "application/json", "Content-Encoding": "gzip"}
    else:
        _HEADERS = {"Content-type": "application/json"}

    _HEADERS["DD-EVP-ORIGIN"] = "aws_forwarder"
    _HEADERS["DD-EVP-ORIGIN-VERSION"] = DD_FORWARDER_VERSION

    storage_tag = get_dd_storage_tag_header()
    if storage_tag != "":
        _HEADERS["DD-STORAGE-TAG"] = storage_tag

    if os.environ.get("DD_STEP_FUNCTIONS_TRACE_ENABLED", "false").lower() == "true":
        _HEADERS["DD-STEP-FUNCTIONS-TRACE-ENABLED"] = "true"

    def __init__(
        self,
        host,
        port,
        no_ssl,
        skip_ssl_validation,
        api_key,
        scrubber,
        is_retry=False,
        timeout=10,
    ):
        self._HEADERS.update({"DD-API-KEY": api_key})
        protocol = "http" if no_ssl else "https"
        self._url = "{}://{}:{}/api/v2/logs".format(protocol, host, port)
        self._scrubber = scrubber
        self._is_retry = is_retry
        self._timeout = timeout
        self._session = None
        self._ssl_validation = not skip_ssl_validation

        if logger.isEnabledFor(logging.DEBUG):
            logger.debug(
                f"Initialized http client for logs intake: "
                f"<host: {host}, port: {port}, url: {self._url}, no_ssl: {no_ssl}, "
                f"skip_ssl_validation: {skip_ssl_validation}, timeout: {timeout}>"
            )

    def _connect(self):
        self._session = FuturesSession(max_workers=DD_MAX_WORKERS)
        # Size the pool like FuturesSession does, so worker threads are not throttled.
        pool_size = max(DD_MAX_WORKERS, DEFAULT_POOLSIZE)
        mount_dd_tls_adapter(
            self._session, pool_connections=pool_size, pool_maxsize=pool_size
        )
        self._session.headers.update(self._HEADERS)

    def _close(self):
        self._session.close()

    def send(self, logs):
        """
        Sends a batch of logs, treating HTTP 5xx as retryable.
        """
        try:
            data = self._scrubber.scrub("[{}]".format(",".join(logs)))
        except ScrubbingException as e:
            raise Exception(f"could not scrub the payload: {e}")
        if DD_USE_COMPRESSION:
            data = compress_logs(data, DD_COMPRESSION_LEVEL)

        headers = {"DD-RETRY-TAG": "true"} if self._is_retry else None
        # Resolve the future here so callers can attribute failures to this batch.
        response = self._session.post(
            self._url,
            data,
            timeout=self._timeout,
            verify=self._ssl_validation,
            headers=headers,
        ).result()
        if response.status_code // 100 == 5:
            raise RetriableException(
                f"Datadog logs intake returned HTTP {response.status_code}"
            )
        response.raise_for_status()

    def __enter__(self):
        self._connect()
        return self

    def __exit__(self, ex_type, ex_value, traceback):
        self._close()
