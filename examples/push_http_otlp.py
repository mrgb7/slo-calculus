"""Seed local VictoriaMetrics with cumulative OTLP counters and histograms.

Requires opentelemetry-proto and -opentelemetry.usePrometheusNaming.
"""
import argparse
import random
import time
from urllib.request import Request, urlopen

from opentelemetry.proto.collector.metrics.v1.metrics_service_pb2 import (
    ExportMetricsServiceRequest,
    ExportMetricsServiceResponse,
)
from opentelemetry.proto.metrics.v1.metrics_pb2 import AGGREGATION_TEMPORALITY_CUMULATIVE


DEPENDENCIES = ("payment-service", "inventory-service", "recommendations", "notification-service")


def observations(ts, service):
    rng = random.Random(ts)
    total = rng.randint(8000, 12000)
    incident = ts // 86400 % 17 == 0 and ts % 86400 < 3600
    errors = rng.randint(1, 8) + (200 if incident else 0)
    slow = rng.randint(30, 90) + (600 if incident else 0)
    # Partition checkout errors into mutually exclusive purchase outcomes.
    both, internal = errors // 5, errors // 8
    payment = (errors - both - internal + 1) // 2
    inventory = errors - both - internal - payment
    outcomes = dict(success=total-errors, payment=payment, inventory=inventory,
                    both=both, internal=internal)
    if service == "payment-service":
        errors, slow = payment + both, slow * 3 // 5
    elif service == "inventory-service":
        errors, slow = inventory + both, slow * 2 // 5
    elif service == "recommendations":
        total, errors, slow = total // 2, rng.randint(4, 25), rng.randint(80, 200)
    elif service == "notification-service":
        total, errors, slow = total - errors, rng.randint(2, 14), rng.randint(40, 100)
    return total, errors, slow, outcomes


def push(service, end):
    endpoint = "http://127.0.0.1:8428/opentelemetry/v1/metrics"
    start = end // 86400 * 86400 - 61 * 86400
    counts = {200: 0, 500: 0}
    journeys = {}
    buckets = [0, 0, 0, 0]
    duration = 0.0
    for day in range(start, end + 1, 86400):
        batch = ExportMetricsServiceRequest()
        resource = batch.resource_metrics.add()
        resource.resource.attributes.add(key="service.name").value.string_value = service
        scope = resource.scope_metrics.add()
        scope.scope.name = "slo-calculus.demo"
        journey = service == "checkout-service"
        name = "checkout.journeys" if journey else "http.requests"
        counter = scope.metrics.add(name=name, unit="{request}").sum
        counter.is_monotonic = True
        counter.aggregation_temporality = AGGREGATION_TEMPORALITY_CUMULATIVE
        if not journey:
            hist = scope.metrics.add(name="http.server.request.duration", unit="s").histogram
            hist.aggregation_temporality = AGGREGATION_TEMPORALITY_CUMULATIVE
        for ts in range(day, min(day + 86400, end + 1), 60):
            total, errors, slow, outcomes = observations(ts, service)
            times = dict(start_time_unix_nano=(start - 60) * 10**9, time_unix_nano=ts * 10**9)
            if journey:
                for outcome, n in outcomes.items():
                    journeys[outcome] = journeys.get(outcome, 0) + n
                    point = counter.data_points.add(as_int=journeys[outcome], **times)
                    point.attributes.add(key="outcome").value.string_value = outcome
                continue
            counts[200] += total - errors
            counts[500] += errors
            for status, value in counts.items():
                point = counter.data_points.add(as_int=value, **times)
                point.attributes.add(key="http.response.status_code").value.int_value = status
            for i, n in enumerate([total // 2, total - total // 2 - slow, slow - errors, errors]):
                buckets[i] += n
                duration += n * (0.05, 0.25, 0.75, 1.5)[i]
            hist.data_points.add(count=sum(buckets), sum=duration, explicit_bounds=[0.1, 0.5, 1],
                                 bucket_counts=buckets, **times)
        req = Request(endpoint, batch.SerializeToString(), {"Content-Type": "application/x-protobuf"})
        with urlopen(req, timeout=15) as response:
            result = ExportMetricsServiceResponse.FromString(response.read())
            if result.partial_success.rejected_data_points:
                raise RuntimeError(result.partial_success)
    print(f"Sent {(end - start) // 60 + 1} minutes of {service} metrics via OTLP/HTTP")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--dependencies-only", action="store_true")
    parser.add_argument("--end", type=int, default=int(time.time()), help="Unix timestamp in seconds")
    args = parser.parse_args()
    services = [] if args.dependencies_only else ["checkout"]
    for service in [*services, *DEPENDENCIES, "checkout-service"]:
        push(service, args.end // 60 * 60)
