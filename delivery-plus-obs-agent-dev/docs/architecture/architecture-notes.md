# Delivery Plus Observability Platform: Architecture Notes

Files: `delivery-plus-observability-architecture.drawio` (open in draw.io / diagrams.net) and an identical `.xml` copy with an XML declaration.

## Summary

A custom Go observability agent runs beside the Delivery Plus workload on a Docker Compose host. It reads container stdout/stderr from log files mounted read-only, runs them through a fixed pipeline, and exports them over authenticated OTLP/TLS to an OpenTelemetry Collector. The Collector routes each signal to its own backend: logs to Loki, metrics to Prometheus, traces to Tempo (later). Grafana is the read-only visualization and alerting layer.

Agent pipeline: Collect (source adapter) → Parse → Normalize → Enrich → Redact → Batch/Buffer (bounded queue) → Export (OTLP).
Redaction runs before export, so scrubbing is done on the host and enrichment metadata is scrubbed too.

### Data flows
1. Application containers → Docker log files → Go agent (solid blue).
2. Go agent → TLS endpoint in the trust boundary (solid green, "Authenticated OTLP over TLS").
3. TLS/mTLS → agent authentication and authorization → request validation and limits → OpenTelemetry Collector (inside the trust boundary).
4. Collector → Loki (logs), Prometheus (agent health metrics), Tempo (traces, later, dashed).
5. Agent self-metrics travel the same authenticated OTLP channel, so Grafana never touches the agent's private interfaces.
6. Grafana → Loki / Prometheus / Tempo with read-only credentials separate from ingestion credentials.

## Legend

| Element | Meaning |
|---|---|
| Solid blue arrow | Application or telemetry data flow |
| Dotted blue arrow | Asynchronous Kafka messaging |
| Thick green arrow | Authenticated, encrypted OTLP over TLS |
| Gray dashed arrow | Future or optional integration |
| Red dotted line / red boxes | Security callouts, restricted access |
| Red dashed container | Trust boundary (ingestion and authorization) |
| Solid outline | Phase 1, Docker Compose MVP |
| Dashed outline, orange | Future, not implemented |
| P1 / P2 / P3 badges | P1 Docker Compose MVP, P2 Kubernetes, P3 traces and correlation |
| Red numbered badges | Control reference into panel F |

Colors: blue workloads/collection, green secure transport, purple storage and processing, gray supporting, orange roadmap, red security. Status is also shown by outline style and text labels, never by color alone.

## Assumptions and architectural decisions

- The Delivery Plus workload is representative; not every component is assumed deployed.
- MVP log source: Docker log files mounted read-only. The Docker Engine API is shown as optional/future, restricted to a narrow read-only proxy. No unrestricted Docker socket is required.
- The OpenTelemetry Collector is the MVP ingestion and processing component. A custom Go ingestion API is an optional future extension.
- TLS provides transport security only; agent authentication and tenant/environment authorization are separate controls. Backends are never exposed to application hosts.
- Prometheus holds agent-health metrics in P1; application metrics only where services are instrumented.
- Tempo and trace correlation are P3. A logs-only agent does not create traces; services need OpenTelemetry instrumentation or another trace source.
- Disk buffering is optional until implemented and needs quota, retention and file permissions.
- Delivery is best-effort: no zero-loss guarantee. Outcomes depend on source retention, acknowledgements, buffering and failure conditions. When the queue is full or the backend is down, the agent drops per policy, counts it, and does not block containers.
- Redaction is best-effort and cannot guarantee every secret is found.
- Kubernetes (DaemonSet, RBAC, NetworkPolicy, limits, metadata enrichment) is P2, drawn dashed. Node-level log collection is distinct from application instrumentation.
- The Go agent interoperates with OpenTelemetry standards; it does not replace the ecosystem.

## Validation checklist

| Check | Result |
|---|---|
| XML well-formed (parsed with Python ElementTree) | Pass |
| `mxfile` / `diagram` / `mxGraphModel` / `root` structure with cells 0 and 1 | Pass |
| All 157 cell IDs unique | Pass |
| All edge source/target and parent references resolve | Pass |
| Every vertex has geometry | Pass |
| No remote images, external icon URLs or custom stencils; only built-in shapes | Pass |
| Special characters escaped | Pass |
| Zones A-F titled; Phase 2 and legend present | Pass |
| Visual render / import into diagrams.net | Not verified here. Open the file in draw.io and nudge any edge labels if needed |

## Implementation notes (agent, Phase 1)

- The source adapter, queue, batcher, OTLP exporter, metrics and health endpoints are implemented in `internal/`; `deploy/compose` runs the full Phase 1 stack.
- Redaction scans the record body, record attributes and resource attributes, so enrichment metadata is scrubbed as the flow description above says.
- Checkpoints record lines read and handed to the pipeline, not backend acknowledgements. This matches the best-effort delivery assumption above.
- The agent container runs as root with all capabilities dropped, a read-only root filesystem and a read-only log mount, because Docker's log files are root-owned.
- Not yet verified by running: see the caveat in the project README.

## Implementation notes (as built, Phase 1)

- Shutdown order: stop sources, close the queue, drain with `OBS_SHUTDOWN_TIMEOUT`, push final metrics (bounded by
  `OBS_EXPORT_TIMEOUT`), stop the health server. Container `stop_grace_period` must exceed the sum (compose: 40 s).
- Export batches are bounded by record count and by estimated bytes (about 4 MiB), under the collector's 8 MiB limit.
- Per-record redaction cannot reassemble secrets split over several log lines (e.g. PEM bodies).
- Agent self-metrics share the log channel, so "agent down" and "collector unreachable" look identical in Prometheus;
  the alert uses `absent()` for that reason.
- Compose mounts only the certificate files each container needs; the CA key stays on the host.
- Status: the code, tests and compose stack have not been executed in an environment with Go/Docker; see
  `VERIFICATION_REPORT.md` in the repository root.

