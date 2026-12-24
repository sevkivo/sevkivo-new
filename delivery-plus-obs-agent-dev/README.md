<div align="center">

<img src="assets/logo.png" alt="Delivery Plus Observability Agent" width="620" />

<br/>

**A lightweight, dependency-free log agent that ships your Docker logs to any OTLP backend.**

<br/>

[![Go](https://img.shields.io/badge/Go-stdlib%20only-00ADD8?style=for-the-badge&logo=go&logoColor=white)](https://go.dev/)
[![OpenTelemetry](https://img.shields.io/badge/OpenTelemetry-OTLP%2FHTTP-425CC7?style=for-the-badge&logo=opentelemetry&logoColor=white)](https://opentelemetry.io/)
[![Docker](https://img.shields.io/badge/Docker-Compose-2496ED?style=for-the-badge&logo=docker&logoColor=white)](https://www.docker.com/)
[![Grafana](https://img.shields.io/badge/Grafana-Dashboards-F46800?style=for-the-badge&logo=grafana&logoColor=white)](https://grafana.com/)
[![Prometheus](https://img.shields.io/badge/Prometheus-Metrics-E6522C?style=for-the-badge&logo=prometheus&logoColor=white)](https://prometheus.io/)

[![Status](https://img.shields.io/badge/phase-1%20MVP-0A50FF?style=flat-square)](#status-phase-1-docker-compose-mvp)
[![Tests](https://img.shields.io/badge/tests-verified%20with%20platform%20limits-orange?style=flat-square&logo=githubactions&logoColor=white)](#status-phase-1-docker-compose-mvp)
[![TLS](https://img.shields.io/badge/TLS%20%2F%20mTLS-supported-success?style=flat-square&logo=letsencrypt&logoColor=white)](#how-it-behaves)
[![Redaction](https://img.shields.io/badge/redaction-best--effort-informational?style=flat-square&logo=hackthebox&logoColor=white)](#how-it-behaves)
[![License](https://img.shields.io/badge/license-TBD-lightgrey?style=flat-square&logo=opensourceinitiative&logoColor=white)](#)

<!-- Replace OWNER/REPO with your GitHub path to enable the live badges -->
[![GitHub stars](https://img.shields.io/github/stars/OWNER/REPO?style=social&logo=github)](https://github.com/OWNER/REPO/stargazers)
[![GitHub forks](https://img.shields.io/github/forks/OWNER/REPO?style=social&logo=github)](https://github.com/OWNER/REPO/network/members)
[![GitHub issues](https://img.shields.io/github/issues/OWNER/REPO?style=social&logo=github)](https://github.com/OWNER/REPO/issues)

<br/>

[**Quick start**](#quick-start) &nbsp;•&nbsp;
[**Configuration**](#configuration) &nbsp;•&nbsp;
[**How it behaves**](#how-it-behaves) &nbsp;•&nbsp;
[**Limitations**](#known-limitations--todo) &nbsp;•&nbsp;
[**AI Investigator**](docs/ai-investigator.md) &nbsp;•&nbsp;
[**Architecture**](#architecture)

</div>

---

## Overview

Custom Go log agent: **Collect → Parse → Normalize → Enrich → Redact → Batch/Buffer → Export (OTLP)**.
Standard library only (no third-party modules). The module path `github.com/delivery-plus/obs-agent`
is a placeholder; rename it in `go.mod` and the imports if needed.

```mermaid
flowchart LR
    A[Collect] --> B[Parse] --> C[Normalize] --> D[Enrich] --> E[Redact] --> F[Batch / Buffer] --> G[Export OTLP]
    style A fill:#0A50FF,color:#fff,stroke:none
    style G fill:#0A50FF,color:#fff,stroke:none
```

## Status (Phase 1, Docker Compose MVP)

| Area | State |
|---|---|
| `model`, `parse`, `normalize`, `enrich`, `redact`, `config` | Existing tests pass in the 2026-10-09 full Go test run |
| `source` (Docker json-file tailer, rotation handling, checkpoints) | Three existing rotation/removal tests fail on Windows due to open-file rename/delete semantics; see verification report |
| `queue`, `batch`, `export` (OTLP/HTTP JSON, TLS/mTLS, bearer token, gzip, retry), `metrics`, `health`, `pipeline` | Existing tests pass in the 2026-10-09 full Go test run |
| `ai-investigator` (incident API, Loki/Prometheus clients, redaction, bounded AI adapter, file store) | Focused tests pass; deterministic HTTP test servers only |
| `cmd/agent`, `cmd/investigator`, Go build and vet | Build and `go vet ./...` pass on 2026-10-09 |
| `Dockerfile`, `deploy/compose` | Written; YAML/JSON parse-checked; cert script **executed** (chain, SAN, mTLS handshake verified with openssl); stack **never started** |
| P2 Kubernetes, P3 traces (Tempo) | Not started (see architecture diagram) |

**Verification caveat:** the original static-only verification described in [VERIFICATION_REPORT.md](VERIFICATION_REPORT.md)
predates the available Go toolchain. On 2026-10-09, `go build ./...`, `go vet ./...`, focused investigator tests,
and both default/profile Compose configuration checks passed. `go test ./...` ran all packages but three
`internal/source` file-rotation/removal tests fail on Windows because the OS does not permit renaming/deleting
files while a tailer has them open; all other packages passed. `go test -race` could not run because this Windows
environment has CGO disabled and no C compiler. The Compose stack itself has not been started.

## Quick start

```sh
make test                       # gofmt check + go vet + go test -race -count=1
make flaky bench fuzz           # repeat timing-sensitive tests, per-record benchmark, 30s fuzz runs
cd deploy/compose
cp .env.example .env
sh certs/gen-certs.sh           # dev CA, server/client certs, ingest token
docker compose --profile demo up -d --build
# Grafana: http://127.0.0.1:3000  (admin / GRAFANA_ADMIN_PASSWORD), dashboard "Observability agent health"
```

## Configuration

All settings are `OBS_*` environment variables, listed with defaults in `internal/config/config.go`.
Required: `OBS_OTLP_ENDPOINT` (must be `https://`; plain `http://` needs `OBS_OTLP_INSECURE=true`).
Secrets come from env or files (`OBS_OTLP_TOKEN_FILE` is re-read when it changes, so tokens can be rotated).

## How it behaves

- **Source.** Reads `/var/lib/docker/containers/<id>/<id>-json.log` from a read-only mount; no Docker socket.
  Service name comes from the `com.docker.compose.service` label in `config.v2.json`.
  Containers present at the first scan honor `OBS_START_AT`; containers created later are read from line 1.
- **Rotation.** Detected by inode; the old file is drained first, then the new one is read from the start.
- **Checkpoints.** Stored in `OBS_STATE_DIR/checkpoints.json` (atomic write, fsync). A checkpoint is the
  position of lines *handed to the pipeline*, not lines the backend acknowledged. After a crash,
  records that were still in the queue are lost.
- **Back-pressure.** The queue is bounded. With `OBS_QUEUE_POLICY=block` (default) tailers pause, and Docker keeps
  the data on disk until its own rotation removes it; containers are never blocked. With `drop_newest`,
  overflow is dropped and counted.
- **Retries.** Exponential backoff with jitter, honoring `Retry-After`. 4xx other than 408/429/401/403 is
  treated as permanent and the batch is dropped and counted. `OBS_RETRY_MAX=0` retries until shutdown.
- **Shutdown.** On SIGTERM: stop reading, drain the queue for up to `OBS_SHUTDOWN_TIMEOUT`, push final metrics.
- **Redaction.** Best-effort pattern matching on body, attributes and resource attributes, before export.
  It cannot catch every secret.
- **Self-metrics.** `obs_agent_*` metrics are pushed over the same authenticated OTLP channel and are also
  served on `OBS_HTTP_ADDR` (default `127.0.0.1:9464`: `/healthz`, `/readyz`, `/metrics`).

## Known limitations / TODO

- **Redaction is per record.** A PEM private key is spread over many log lines and Docker emits one record per
  line, so only the `-----BEGIN ... PRIVATE KEY-----` line is scrubbed; the base64 body lines are not. The same holds
  for any secret split across records (Docker also splits messages over 16 KiB). Keep key material out of logs.
  Secrets containing spaces, quotes or `/`/`@` (in URL passwords) are only partly matched. The `secret_kv` rule can
  leave a stray `]` after a replaced value.
- Plain-text severity is a heuristic on the first 96 bytes ("... info ..." in an error line is read as INFO).
  Numeric levels (pino/bunyan `"level":30`) are not mapped; they stay an attribute and severity is unspecified.
- **Memory bound** is `OBS_QUEUE_SIZE` records, not bytes; the worst case is `QUEUE_SIZE x MAX_LINE_BYTES`
  (8192 x 256 KiB). Lower `OBS_MAX_LINE_BYTES` for tighter bounds. Compose sets `mem_limit: 256m` and `GOMEMLIMIT`.
- Export batches are capped at about 4 MiB estimated (`maxBatchBytes`) so they stay under the collector's 8 MiB limit.
  JSON escaping of `<`, `>`, `&` and control characters can expand a body up to 6x.
- A 4xx (other than 408/429/401/403) drops the whole batch. Loki rejecting one over-old entry
  (`reject_old_samples_max_age`, default 1 week; relevant with `OBS_START_AT=beginning`) or an over-long line can
  therefore cost a batch. Watch `obs_agent_records_dropped_total{reason="export_failed"}`.
- Reading Docker's root-owned logs: uid 0 owns them (mode 0640), so a normal host needs **no** capability even with
  `cap_drop: ALL`. With `userns-remap`, rootless Docker, or a non-root user, add `DAC_READ_SEARCH` (or a group/ACL);
  on SELinux hosts the bind mount may additionally need a label option. Not verified on a real host.
- Dev certificate keys are world-readable (0644) so non-root containers can read them. Use 0400/0440 and a proper
  CA in production. The compose file mounts each cert file individually so the agent never sees `ca.key` or the
  collector's `server.key`; rotate the token file in place (a `mv` replacement breaks a single-file bind mount).
- TLS minimum is 1.2 (both ends are under your control, so 1.3 is a reasonable hardening).
- `ObsAgentNotExporting` relies on `absent()`: agent metrics use the same channel as logs, so if the collector is
  unreachable the series disappears (collector `metric_expiration`, 5 m).

- Delivery is best-effort (no zero-loss guarantee); there is no disk buffer yet.
- Docker splits messages over 16 KiB into several entries; they are exported as separate records.
- Docker's log files are root-owned, so the container runs as root with all capabilities dropped, a read-only
  root filesystem and a read-only log mount. A non-root setup needs a group/ACL on the host log directory.
- One shared ingest token = one tenant. Per-environment authorization (e.g. Loki `X-Scope-OrgID`) is not implemented.
- Collector/Loki/Prometheus/Grafana image tags in the compose file are pinned to older releases for
  reproducibility; bump them after checking release notes. Collector option names (`bearertokenauth`
  `filename`, `max_request_body_size`) should be verified against the version you deploy.
- Dev certificates are for local use only.

## AI Incident Investigator (optional)

An independent, read-only Go service can investigate incidents using the configured Loki and Prometheus APIs. It does not run in the agent's log ingestion path; it can be started separately with `docker compose --profile investigator ...`. By default it produces a deterministic, evidence-linked report. An OpenAI-compatible model can be configured optionally. See [AI Investigator documentation](docs/ai-investigator.md) for setup, API examples, data limits, and security details.

## Architecture

Diagram (`.drawio`, plus an `.xml` copy) and notes are in `docs/architecture/`.

---

<div align="center">

Made by the **Delivery Plus** team

[![Go](https://img.shields.io/badge/-Go-00ADD8?style=flat-square&logo=go&logoColor=white)](https://go.dev/)
[![Docker](https://img.shields.io/badge/-Docker-2496ED?style=flat-square&logo=docker&logoColor=white)](https://www.docker.com/)
[![OpenTelemetry](https://img.shields.io/badge/-OpenTelemetry-425CC7?style=flat-square&logo=opentelemetry&logoColor=white)](https://opentelemetry.io/)
[![Grafana](https://img.shields.io/badge/-Grafana-F46800?style=flat-square&logo=grafana&logoColor=white)](https://grafana.com/)
[![GitHub](https://img.shields.io/badge/-GitHub-181717?style=flat-square&logo=github&logoColor=white)](https://github.com/)

</div>