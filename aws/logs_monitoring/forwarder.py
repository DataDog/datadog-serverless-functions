# Unless explicitly stated otherwise all files in this repository are licensed
# under the Apache License Version 2.0.
# This product includes software developed at Datadog (https://www.datadoghq.com/).
# Copyright 2021 Datadog, Inc.


import json
import logging
import os

from logs.datadog_batcher import DatadogBatcher
from logs.datadog_client import DatadogClient
from logs.datadog_http_client import DatadogHTTPClient
from logs.datadog_matcher import DatadogMatcher
from logs.datadog_scrubber import DatadogScrubber
from retry import create_storage
from retry.enums import RetryPrefix
from settings import (
    DD_FORWARD_LOG,
    DD_NO_SSL,
    DD_PORT,
    DD_SKIP_SSL_VALIDATION,
    DD_STORE_FAILED_EVENTS,
    DD_TRACE_INTAKE_URL,
    DD_URL,
    EXCLUDE_AT_MATCH,
    INCLUDE_AT_MATCH,
    SCRUBBING_RULE_CONFIGS,
    get_api_key,
    invalidate_api_key,
)
from telemetry import send_event_metric, send_log_metric
from trace_forwarder.connection import TraceConnection

logger = logging.getLogger()
logger.setLevel(logging.getLevelName(os.environ.get("DD_LOG_LEVEL", "INFO").upper()))


class Forwarder:
    def __init__(self, function_prefix):
        self._trace_api_key = get_api_key()
        self.trace_connection = TraceConnection(
            DD_TRACE_INTAKE_URL, self._trace_api_key, DD_SKIP_SSL_VALIDATION
        )
        self.storage = create_storage(function_prefix)
        self._scrubber = DatadogScrubber(SCRUBBING_RULE_CONFIGS)
        self._matcher = DatadogMatcher(
            include_pattern=INCLUDE_AT_MATCH, exclude_pattern=EXCLUDE_AT_MATCH
        )
        self._batcher = DatadogBatcher(
            max_item_size_bytes=1000 * 1000,
            max_batch_size_bytes=4500 * 1000,
            max_items_count=1000,
        )

    def forward(self, logs, metrics, traces, remaining_time_provider=None):
        """
        Forward logs, metrics, and traces to Datadog in a background thread.
        """
        if DD_FORWARD_LOG:
            self._forward_logs(logs, remaining_time_provider=remaining_time_provider)
        self._forward_metrics(metrics)
        self._forward_traces(traces)

    def retry(self, remaining_time_provider=None):
        """
        Retry forwarding logs, metrics, and traces to Datadog.
        """
        for prefix in RetryPrefix:
            self._retry_prefix(prefix, remaining_time_provider)

    def _retry_prefix(self, prefix, remaining_time_provider=None):
        if logger.isEnabledFor(logging.DEBUG):
            logger.debug(f"Retrying {prefix} data")

        key_data = self.storage.get_data(prefix)

        for k, d in key_data.items():
            if d is None:
                continue
            match prefix:
                case RetryPrefix.LOGS:
                    self._forward_logs(
                        d, key=k, remaining_time_provider=remaining_time_provider
                    )
                case RetryPrefix.METRICS:
                    self._forward_metrics(d, key=k)
                case RetryPrefix.TRACES:
                    self._forward_traces(d, key=k)

    def _forward_logs(self, logs, key=None, remaining_time_provider=None):
        """Forward logs to Datadog"""
        if logger.isEnabledFor(logging.DEBUG):
            logger.debug(f"Forwarding {len(logs)} logs")

        logs_to_forward = []
        for log in logs:
            if key:
                try:
                    log = json.loads(log)
                except Exception:
                    logger.warning(f"cannot deserialize stored log for retry: {log}")

            evaluated_log = log
            to_forward = None

            if isinstance(log, dict):
                if log.get("message"):
                    evaluated_log = log["message"]
                else:
                    to_forward = dump_event(log)
                    evaluated_log = to_forward

            if self._matcher.match(evaluated_log):
                if to_forward is None:
                    logs_to_forward.append(dump_event(log))
                else:
                    logs_to_forward.append(to_forward)

        cli = DatadogHTTPClient(
            DD_URL,
            DD_PORT,
            DD_NO_SSL,
            DD_SKIP_SSL_VALIDATION,
            get_api_key(),
            self._scrubber,
            is_retry=bool(key),
        )

        failed_logs = []
        forwarded_count = 0
        with DatadogClient(
            cli, remaining_time_provider=remaining_time_provider
        ) as client:
            for batch in self._batcher.batch(logs_to_forward):
                try:
                    client.send(batch)
                except Exception as e:
                    logger.error(f"Exception while forwarding log batch {batch}: {e}")
                    status_code = getattr(
                        getattr(e, "response", None), "status_code", None
                    )
                    if status_code in (401, 403):
                        invalidate_api_key()
                    failed_logs.extend(batch)
                else:
                    forwarded_count += len(batch)
                    if logger.isEnabledFor(logging.DEBUG):
                        logger.debug(f"Forwarded log batch: {batch}")

        if key:
            if failed_logs:
                self.storage.replace_data(key, RetryPrefix.LOGS, failed_logs)
            else:
                self.storage.delete_data(key)
        elif DD_STORE_FAILED_EVENTS and failed_logs:
            self.storage.store_data(RetryPrefix.LOGS, failed_logs)

        if failed_logs:
            send_event_metric("logs_failed", failed_logs)

        send_event_metric("logs_forwarded", forwarded_count)

    def _forward_metrics(self, metrics, key=None):
        """
        Forward custom metrics submitted via logs to Datadog in a background thread
        using `lambda_metric` that is provided by the Datadog Python Lambda Layer.
        """
        if logger.isEnabledFor(logging.DEBUG):
            logger.debug(f"Forwarding {len(metrics)} metrics")

        failed_metrics = []
        for metric in metrics:
            try:
                send_log_metric(metric)
            except Exception as e:
                logger.error(
                    f"Exception while forwarding metric {json.dumps(metric)}: {e}"
                )
                failed_metrics.append(metric)
            else:
                if logger.isEnabledFor(logging.DEBUG):
                    logger.debug(f"Forwarded metric: {json.dumps(metric)}")

        if key:
            if failed_metrics:
                self.storage.replace_data(key, RetryPrefix.METRICS, failed_metrics)
            else:
                self.storage.delete_data(key)
        elif DD_STORE_FAILED_EVENTS and failed_metrics:
            self.storage.store_data(RetryPrefix.METRICS, failed_metrics)

        if failed_metrics:
            send_event_metric("metrics_failed", failed_metrics)

        send_event_metric("metrics_forwarded", len(metrics) - len(failed_metrics))

    def _forward_traces(self, traces, key=None):
        if not traces:
            return

        if logger.isEnabledFor(logging.DEBUG):
            logger.debug(f"Forwarding {len(traces)} traces")

        api_key = get_api_key()
        if api_key != self._trace_api_key:
            self.trace_connection.configure(
                DD_TRACE_INTAKE_URL, api_key, DD_SKIP_SSL_VALIDATION
            )
            self._trace_api_key = api_key

        try:
            serialized_trace_paylods = json.dumps(traces)
            self.trace_connection.send_traces(serialized_trace_paylods)
        except Exception as e:
            logger.error(
                f"Exception while forwarding traces {serialized_trace_paylods}: {e}"
            )
            if DD_STORE_FAILED_EVENTS and not key:
                self.storage.store_data(RetryPrefix.TRACES, traces)
        else:
            if logger.isEnabledFor(logging.DEBUG):
                logger.debug(f"Forwarded traces: {serialized_trace_paylods}")
            if key:
                self.storage.delete_data(key)
            send_event_metric("traces_forwarded", len(traces))


def dump_event(event):
    return json.dumps(event, ensure_ascii=False)
