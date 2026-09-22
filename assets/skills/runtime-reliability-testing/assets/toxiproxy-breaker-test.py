import os
import time
from urllib.parse import urlparse

import requests
from toxiproxy import Toxiproxy

# EXAMPLE values only; target owners must provide bounded SLOs and endpoint provenance.
TARGET = {
    "toxiproxy_url": os.getenv("TOXIPROXY_URL", "http://localhost:8474"),
    "service_url": os.getenv("SERVICE_URL", "http://localhost:8000/api/checkout"),
    "proxy_name": os.getenv("PROXY_NAME", "upstream_dependency"),
    "request_timeout": float(os.getenv("REQUEST_TIMEOUT", "2")),
    "failure_count": int(os.getenv("FAILURE_COUNT", "5")),
    "fail_fast_ms": float(os.getenv("FAIL_FAST_MS", "25")),
    "sleep_window": float(os.getenv("SLEEP_WINDOW", "5")),
    "accepted_fallback": os.getenv("ACCEPTED_FALLBACK", "202,503").split(","),
    "expected_retry_count": int(os.getenv("EXPECTED_RETRY_COUNT", "0")),
    "retry_count_header": os.getenv("RETRY_COUNT_HEADER", "X-Retry-Count"),
    "retry_jitter_header": os.getenv("RETRY_JITTER_HEADER", "X-Retry-Delay-Ms"),
    "retry_jitter_min_ms": float(os.getenv("RETRY_JITTER_MIN_MS", "0")),
    "retry_jitter_max_ms": float(os.getenv("RETRY_JITTER_MAX_MS", "1000")),
    "half_open_probe_count": int(os.getenv("HALF_OPEN_PROBE_COUNT", "1")),
}


def validate_target(target):
    if not all(target.get(k) for k in ("toxiproxy_url", "service_url", "proxy_name")):
        raise ValueError("toxiproxy_url, service_url, and proxy_name are required")
    if target["request_timeout"] <= 0 or target["failure_count"] < 1:
        raise ValueError("timeouts and failure_count must be bounded positive values")
    if target["expected_retry_count"] < 0 or target["half_open_probe_count"] < 1:
        raise ValueError("retry count and half-open probe count must be non-negative/positive")
    if target["retry_jitter_min_ms"] < 0 or target["retry_jitter_max_ms"] < target["retry_jitter_min_ms"]:
        raise ValueError("retry jitter bounds are invalid")


def json_body(response):
    try:
        return response.json()
    except ValueError as exc:
        raise AssertionError("response did not contain the target JSON oracle") from exc


# EXAMPLE oracle: replace with target-owned body/schema and breaker-state evidence.
def validate_response(response, expected="closed"):
    body = json_body(response)
    return response.status_code == 200 and body.get("state") == expected and body.get("ok") is True


def validate_fallback(response, target):
    body = json_body(response)
    return response.status_code in {int(x) for x in target["accepted_fallback"]} and body.get("fallback") is True


def observe_state(response):
    body = json_body(response)
    return response.headers.get("X-Circuit-State") or body.get("state")


def retry_observation(response, target):
    body = json_body(response)
    retry_count = response.headers.get(target["retry_count_header"], body.get("retry_count"))
    jitter_ms = response.headers.get(target["retry_jitter_header"], body.get("retry_delay_ms"))
    if retry_count is None or jitter_ms is None:
        raise AssertionError("response omitted retry-count or retry-jitter telemetry")
    try:
        return int(retry_count), float(jitter_ms)
    except (TypeError, ValueError) as exc:
        raise AssertionError("retry telemetry was not numeric") from exc


def assert_retry_contract(response, target):
    retry_count, jitter_ms = retry_observation(response, target)
    assert retry_count == target["expected_retry_count"], (
        f"retry count mismatch: expected {target['expected_retry_count']}, got {retry_count}"
    )
    assert target["retry_jitter_min_ms"] <= jitter_ms <= target["retry_jitter_max_ms"], (
        f"retry jitter outside bounds: {jitter_ms}ms"
    )


def test_circuit_breaker_resilience(target=TARGET):
    validate_target(target)
    endpoint = urlparse(target["toxiproxy_url"])
    client = Toxiproxy(host=endpoint.hostname, port=endpoint.port or 8474)
    proxy = client.get_proxy(target["proxy_name"])
    owned = "gentle-runtime-latency-spike"
    timeout = target["request_timeout"]
    transitions = []
    try:
        baseline = requests.post(target["service_url"], json={"amount": 10}, timeout=timeout)
        assert validate_response(baseline), "baseline semantic/state oracle failed"
        transitions.append(str(observe_state(baseline)).upper())

        proxy.add_toxic(
            name=owned,
            type="latency",
            stream="upstream",
            attributes={"latency": 3000, "jitter": 100},
        )
        timeout_count = 0
        for _ in range(target["failure_count"]):
            try:
                requests.post(target["service_url"], json={"amount": 10}, timeout=timeout)
            except requests.exceptions.Timeout:
                timeout_count += 1
        assert timeout_count > 0, "failure toxic produced no expected timeout"

        started = time.perf_counter()
        fast_fail = requests.post(target["service_url"], json={"amount": 10}, timeout=timeout)
        elapsed_ms = (time.perf_counter() - started) * 1000
        assert elapsed_ms < target["fail_fast_ms"], f"fail-fast bound exceeded: {elapsed_ms:.2f}ms"
        assert validate_fallback(fast_fail, target), "fallback response shape/status oracle failed"
        transitions.append(str(observe_state(fast_fail)).upper())
        assert transitions[-1] == "OPEN", f"expected OPEN, observed {transitions[-1]}"
        assert_retry_contract(fast_fail, target)

        time.sleep(target["sleep_window"])
        for probe_index in range(target["half_open_probe_count"]):
            probe = requests.post(target["service_url"], json={"amount": 10}, timeout=timeout)
            state = str(observe_state(probe)).upper()
            if probe_index == 0:
                assert state == "HALF-OPEN", f"expected HALF-OPEN probe, observed {state}"
                transitions.append(state)
            assert validate_response(probe, state.lower()), "half-open probe semantic oracle failed"

        recovery = requests.post(target["service_url"], json={"amount": 10}, timeout=timeout)
        assert validate_response(recovery, "closed"), "recovery semantic/state oracle failed"
        transitions.append(str(observe_state(recovery)).upper())
        assert transitions == ["CLOSED", "OPEN", "HALF-OPEN", "CLOSED"], (
            f"breaker transition sequence mismatch: {transitions}"
        )
    finally:
        try:
            proxy.destroy_toxic(owned)
        except Exception:
            pass


if __name__ == "__main__":
    test_circuit_breaker_resilience()
