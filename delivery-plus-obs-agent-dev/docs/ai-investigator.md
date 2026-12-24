# AI Incident Investigator (MVP)

The investigator is an optional, read-only HTTP service. It is separate from `obs-agent`: the existing collector continues to collect and export logs when the investigator, Loki, Prometheus, or an AI provider is unavailable. It does not execute shell commands, change infrastructure, deploy code, or modify source files.

## Architecture and evidence flow

```text
Alert or operator
  -> authenticated POST /api/v1/incidents
  -> validate request and persist accepted state
  -> query Loki logs and configured Prometheus agent metrics
  -> redact, bound, deduplicate and correlate evidence
  -> deterministic summary OR optional OpenAI-compatible analysis
  -> persist JSON report; GET /api/v1/incidents/{incident_id}
```

`ai-investigator` uses the Compose `obs` network to call `loki:3100` and `prometheus:9090`. It does not need the Docker socket, host log directory, or host root. No API port is published by the Compose file; callers must be on the private Compose network or use a separately configured authenticated reverse proxy.

The file-backed store writes one atomic JSON record per incident to a persistent volume. This is intentionally a single-instance MVP; it is not a shared database, distributed lock, or multi-replica store. Use an external database and idempotency coordination before running multiple instances.

### Current evidence contract and limitations

- The agent puts `service.name`, `deployment.environment`, `host.name`, and source container attributes into OTLP resource attributes. Loki's OTLP ingestion normally maps `service.name` to the indexed `service_name` label; this code uses `deployment_environment`, `host_name`, and `trace_id` as Loki label/structured-metadata filters. Confirm the actual names on the deployed Loki version before using host/environment/trace filters. `request_id` is searched in the log body because it is an application-defined attribute and is not guaranteed to be an indexed label.
- Loki returns at most 200 log records per incident. Identical messages are grouped with occurrence counts and first/last timestamps to preserve basic burst evidence. The investigator asks Loki for the named service and bounded incident window; it does not accept arbitrary LogQL from clients.
- Prometheus queries only the agent metrics actually declared by this repository: `obs_agent_records_exported_total`, `obs_agent_records_dropped_total`, `obs_agent_export_last_success_timestamp_seconds`, `obs_agent_queue_depth`, `obs_agent_queue_capacity`, and `obs_agent_export_retries_total`. Returned series and response size are capped. The current Compose Prometheus config does not scrape Delivery Plus application request/error/latency metrics, so those are explicitly unavailable, not inferred.
- The investigator does not have a deployment-history adapter. Reports say this information is unavailable rather than guessing a release.
- Prometheus evidence includes bounded samples and a first-to-last value change for each returned series. This is a trend summary, not an anomaly threshold or a claim of statistical significance.
- Data-source errors, missing evidence, model errors and schema errors are reflected in `status`, `errors`, and `evidence_gaps`. A deterministic summary can still be returned if the model fails; that outcome is marked `partial` and `deterministic_fallback`.
- The LLM gets at most `AI_MAX_INPUT_RECORDS` evidence records and a 256 KiB serialized context. Its output must match a strict JSON schema and cite existing evidence IDs for facts and timeline events. Confidence is qualitative, not calibrated. All recommendations are advisory and `automatic_execution_allowed` is forced to `false`.

## Configuration

Set these environment variables for the investigator process:

| Variable | Default | Purpose |
|---|---|---|
| `INVESTIGATOR_ADDR` | `0.0.0.0:8080` | Listen address |
| `INVESTIGATOR_API_TOKEN` | required, minimum 32 characters | Bearer token for incident intake and retrieval |
| `LOKI_URL` | `http://loki:3100` | Loki base URL |
| `PROMETHEUS_URL` | `http://prometheus:9090` | Prometheus base URL |
| `INVESTIGATOR_STORE_DIR` | `/var/lib/ai-investigator` | Persistent report directory |
| `INVESTIGATOR_DATA_TIMEOUT` | `8s` | Timeout for each telemetry HTTP request |
| `INVESTIGATOR_MAX_CONCURRENCY` | `4` | Maximum in-flight incidents (1–32) |
| `AI_MAX_INPUT_RECORDS` | `200` | Maximum evidence entries passed into analysis (1–500) |
| `AI_PROVIDER` | unset | Empty selects deterministic analysis; currently supported value is `openai-compatible` |
| `AI_MODEL` | required with provider | Model name sent to the configured API |
| `AI_API_KEY` | required with provider | Provider credential; never logged |
| `AI_BASE_URL` | `https://api.openai.com/v1` | OpenAI-compatible API base URL |
| `AI_REQUEST_TIMEOUT` | `30s` | Single bounded model request timeout |
| `AI_MAX_OUTPUT_TOKENS` | `2000` | Model output token limit (128–8192) |

`INVESTIGATOR_API_TOKEN` is mandatory even when the AI provider is disabled. Generate a unique secret (at least 32 characters), keep it in a secrets manager or an untracked local `.env`, and do not commit it. AI credentials are sent only to `AI_BASE_URL`. Incident text and telemetry sent there are best-effort scrubbed first; do not send regulated or highly sensitive data without reviewing the provider, retention policy, and redaction requirements.

## Run locally

From the repository root:

```sh
export INVESTIGATOR_API_TOKEN="$(openssl rand -hex 32)"
export LOKI_URL="http://localhost:3100"
export PROMETHEUS_URL="http://localhost:9090"
export INVESTIGATOR_STORE_DIR="./state/ai-investigator"
go run ./cmd/investigator
```

Loki and Prometheus must already be reachable at those addresses. No model key is required for deterministic reports.

## Run with Docker Compose

From `deploy/compose`:

```sh
cp .env.example .env
# Set INVESTIGATOR_API_TOKEN in .env to a random value of at least 32 characters.
docker compose --profile investigator up -d --build
docker compose --profile investigator ps
```

The profile is opt-in so the existing log collection stack remains unchanged by default. The investigator shares the internal `obs` network, has a persistent named volume, runs as a non-root user with a read-only root filesystem, and does not publish port 8080. Configure access through a private network or an authenticated TLS-terminating proxy; do not expose it directly to the public internet.

## API

All API routes below except `/healthz`, `/readyz`, and `/metrics` require:

```http
Authorization: Bearer <INVESTIGATOR_API_TOKEN>
```

Create an investigation (the maximum request body is 16 KiB; time windows are capped at six hours):

```sh
curl --fail-with-body \
  -H "Authorization: Bearer ${INVESTIGATOR_API_TOKEN}" \
  -H "Content-Type: application/json" \
  -d '{
    "alert_name": "HighOrderServiceErrorRate",
    "severity": "critical",
    "service_name": "order-service",
    "host_name": "delivery-host-01",
    "environment": "staging",
    "summary": "Order creation failures increased",
    "description": "Timeouts were reported during order creation",
    "start_time": "2026-10-09T10:00:00Z",
    "end_time": "2026-10-09T10:10:00Z",
    "trace_id": null,
    "request_id": null,
    "labels": {"team": "backend", "source": "prometheus"}
  }' \
  "http://<private-investigator-host>:8080/api/v1/incidents"
```

The response is a persisted structured report with `incident_id`, status (`completed`, `partial`, or `failed`), analysis mode, observed facts, hypotheses, timeline, diagnostics, evidence, and evidence gaps. Supply an optional `incident_id` in the request to make retries for that incident idempotent; a repeated ID returns the stored report instead of starting another investigation.

Retrieve the persisted report:

```sh
curl --fail-with-body \
  -H "Authorization: Bearer ${INVESTIGATOR_API_TOKEN}" \
  "http://<private-investigator-host>:8080/api/v1/incidents/<incident_id>"
```

Malformed JSON or validation failures return 400, oversized requests 413, invalid credentials 401, and concurrency saturation 503. Source failures are returned as a persisted partial report where possible. `GET /healthz` is liveness; `GET /readyz` reports whether the HTTP service is ready to accept work. `GET /metrics` exposes investigator counters in Prometheus text format. It includes bounded route/status labels and no incident IDs. Example metrics include:

- `ai_investigator_investigations_started_total`
- `ai_investigator_investigations_total{status="completed|partial"}`
- `ai_investigator_source_failures_total{source="loki|prometheus"}`
- `ai_investigator_llm_failures_total`
- `ai_investigator_duration_seconds_total`
- `ai_investigator_http_requests_total{route,status}`

For Prometheus to scrape these metrics in a production deployment, add the private investigator address as a scrape target; the bundled stack keeps the profile disabled by default and does not expose a host port.

## Persistence, security, and known limitations

- On startup, records left in `accepted`, `collecting_evidence`, or `analyzing` are changed to `failed` with a restart-interruption note. Completed reports remain available after restart.
- File storage is single-process/single-instance. Do not mount the same store into multiple replicas.
- The store has no automatic retention or compaction yet; operators must budget and manage its persistent volume.
- API bearer authentication uses constant-time comparison. Metrics and health routes are intentionally unauthenticated for internal health/scrape access; network policy must keep them private.
- HTTP APIs use fixed, validated query templates, strict request decoding, body/response limits, timeouts, output validation, limited concurrency, and no LLM tool execution.
- Existing log redaction is reused and applied again to incident text, evidence, model results, and persisted content. Pattern-based redaction is not a guarantee that all secrets or personal data are removed.
- The MVP has no Alertmanager webhook, rate limit beyond in-flight concurrency, application service-health probe, deployment history, distributed tracing backend, token-usage accounting, distributed store, or autonomous remediation. It is a logs-plus-agent-metrics investigator, not a verified root-cause oracle.
- `completed` means the bounded collection and analysis workflow finished; it does not mean a cause was proven or an incident was fixed. Check report evidence and gaps. A status can remain `partial` if any collector/provider failed or no usable evidence was found.

## Validation

Run the investigator unit/integration tests and the original agent regression suite:

```sh
go test -race -count=1 ./internal/investigator ./cmd/investigator
go test -race -count=1 ./...
go vet ./...
```

Validate Compose without starting containers:

```sh
docker compose -f deploy/compose/docker-compose.yml --env-file deploy/compose/.env.example config --quiet
docker compose -f deploy/compose/docker-compose.yml --env-file deploy/compose/.env.example --profile investigator config --quiet
```

Validation observed on 2026-10-09 (Windows): `go test -count=1 ./internal/investigator ./cmd/investigator`, `go build ./...`, and `go vet ./...` passed. The full `go test -count=1 ./...` run passed all packages except three existing `internal/source` tests that require POSIX-like rename/unlink behavior while files are open. `go test -race` was unavailable because CGO is disabled and there is no C compiler. Both default and investigator-profile Compose `config --quiet` checks passed. No Compose containers were started, so live Loki/Prometheus/provider operation remains unverified.

Live Loki/Prometheus/LLM behavior requires those services; automated tests use local deterministic HTTP test servers.
