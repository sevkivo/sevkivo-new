# Verification report: Delivery Plus Observability Agent

**Historical note:** the original verification pass below was a static review. At that time, the code had not been
compiled, vetted, tested or run. A later validation of the AI Investigator changes and current Go tree is recorded
in section 10.

The environment for the original pass had no Go toolchain, no Docker, and no network (`go.dev`, PyPI, npm and the Go proxy all return
`x-deny-reason: host_not_allowed`). Every item that needs Go or Docker is **NOT RUN**. What was executed is listed
under "Evidence actually obtained".

## 1. Environment

| Item | Result |
|---|---|
| Go | not installed (`go: not found`); no `gccgo`, no tree-sitter. Needs >= 1.22 |
| Docker / compose | not installed |
| Network | blocked (all package indexes and go.dev) |
| Available and used | `openssl`, `sh`, Python 3.12 (PyYAML, Pygments) |

## 2. Step 1: build and unit tests

| Check | Status | Evidence |
|---|---|---|
| `go version` | NOT RUN | binary absent |
| `gofmt -l .` | NOT RUN | cannot be verified by hand. New code was written to gofmt style; long one-line closures were expanded on purpose |
| `go vet ./...` | NOT RUN | |
| `go build ./...` | NOT RUN | substitutes below are weak evidence only |
| `go test -race -count=1 ./...` | NOT RUN | |
| `-count=20 -race` on source/batch/queue/pipeline | NOT RUN | `make flaky` added |

Substitutes (not equivalent to compiling): (a) every `.go` file read in full, playing compiler, including all
existing tests; (b) Python lexical check, balanced `()[]{}` and no lexer errors in all 39 `.go` files: **PASS**;
(c) import check with the Go lexer, every import used and no unimported stdlib package referenced: **PASS**;
(d) all existing and new redact/normalize test expectations were hand-traced; the redaction logic was also
**executed in a Python port** (see section 6).

Result of the read-through: I found **no compile errors** in the original code or tests, but that is a statement
about my reading, not a compiler. Residual risks I could not rule out: gofmt alignment, `go vet` findings, and type
errors in the ~1,100 new test lines and the edited source files.

## 3. Bugs found and fixed (all by reading; none reproduced by running)

| # | File | Problem | Fix / why |
|---|---|---|---|
| 1 | `internal/pipeline/pipeline.go` | `httpErr` written by a watcher goroutine and read by `Run` with no synchronization: a data race if the HTTP server fails at the moment of shutdown | Watcher now signals `watchDone`; `Run` calls `cancelRun()` then `<-watchDone` before reading |
| 2 | `internal/pipeline/pipeline.go` | Redaction callback called `reg.Counter(...)` (mutex + label map + key string) on every redaction, on the per-record hot path | Per-rule counters cached in a `sync.Map` |
| 3 | `internal/pipeline/pipeline.go` | Batches limited only by record count: 512 x 256 KiB lines could exceed the collector's 8 MiB limit; 413 is "permanent", so the batch is dropped | New `batch.RunLimited` with an estimated-bytes cap (4 MiB); `Run` keeps its signature |
| 4 | `internal/pipeline/pipeline.go`, `export.go` | Idle HTTP connections never closed (goroutine/conn leak on shutdown, noisy in leak checks) | `Exporter.Close()`, deferred in `Run` |
| 5 | `internal/pipeline/pipeline.go` | Silent insecure setups | Warnings for `OBS_OTLP_INSECURE` (token sent in clear) and a non-loopback `OBS_HTTP_ADDR` (unauthenticated `/metrics`) |
| 6 | `internal/source/tailer.go` | If a read error coincided with rotation detection, the reopen used `openRetry` and could seek into the **new** file at the **old** offset, silently skipping lines | On error with `rotated` set, reset offset and use `openRotated` |
| 7 | `internal/export/export.go` | Token cache keyed on mtime only; an overwrite within the same timestamp tick keeps the stale token | Cache keyed on mtime **and** size |
| 8 | `internal/export/export.go` | `Retry-After` only parsed as seconds; the HTTP-date form was ignored | `http.ParseTime` fallback |
| 9 | `internal/redact/redact.go` | Card rule capped runs at 19 digits, so `id 12 4111 1111 1111 1111` (a card preceded by another number) was **not redacted** | Regex allows grouped runs up to 32 digits; `cardReplace` tries group-aligned windows and redacts every card in the run. Unbroken digit runs are still judged only as a whole, so long numeric IDs are untouched |
| 10 | `internal/redact/redact.go` | Performance: 9 regexes over body + every attribute + ~8 resource values per record | ASCII substring prefilters per rule and for key matching, strict supersets of what each regex can match (verified, section 6). Accepted divergence: look-alike Unicode case folds such as U+017F are not mirrored |
| 11 | `internal/config/config.go` | `OBS_RETRY_MAX` error said "must be positive" although 0 is valid; validation iterated maps so error order was random | Dedicated message; ordered slices |
| 12 | `deploy/compose/docker-compose.yml` | Docker's default 10 s stop timeout vs a worst-case graceful shutdown of 15 s drain + 10 s final push + 5 s HTTP: SIGKILL mid-drain | `stop_grace_period: 40s` |
| 13 | `deploy/compose/alerts.yml` | `ObsAgentNotExporting` could not fire in its main scenario: metrics share the channel with logs, so with the collector down the series expires (5 m) and `time() - max(...)` returns empty | `... or absent(...)` |
| 14 | `deploy/compose/docker-compose.yml` | Whole `certs/` directory (incl. `ca.key` and the collector's `server.key`) mounted into the agent, which handles untrusted log content | Single-file mounts per container |
| 15 | `deploy/compose/docker-compose.yml`, `loki.yaml` | No memory ceiling; Loki phones home usage stats | `mem_limit: 256m`, `GOMEMLIMIT`; `analytics.reporting_enabled: false` |
| 16 | `Makefile` | `make test` claimed vet but did not run it; no gofmt/flaky/bench/fuzz targets | Added |

Not changed on purpose: `secret_kv` can leave a stray `]` when it re-redacts an already-redacted value
(`token=<jwt>` -> `token=[REDACTED:secret]]`); the secret is removed, so cosmetic only.

## 4. Step 2: added tests (all NOT RUN; each in its own `*_extra_test.go`)

| File | Covers |
|---|---|
| `export/export_extra_test.go` | real mTLS against `httptest` with stdlib-generated CA/certs (client CN seen by server); token rotation through the server; missing client cert and untrusted server both fail without reaching the handler; Retry-After as seconds, date and garbage; Retry-After honored but capped by max backoff; OTLP JSON shape (int64 as strings, hex IDs) |
| `source/source_extra_test.go` | `consume()` offset accounting (partial lines across chunks, over-long discard across chunks and in one chunk, exact-limit line, empty lines, refused emit); resume after rotation while the agent was down; resume after truncation while down; removed container stops its tailer and deletes its checkpoint; goroutine-leak check after stop |
| `pipeline/pipeline_extra_test.go` | queue-full drop counting and never blocking; block policy returns false on ctx end; parse-error counting; shutdown bounded with an unresponsive backend; `isLoopback`; **`BenchmarkPerRecord`** (json_clean / json_secrets / plain_text, with allocs) |
| `batch/batch_extra_test.go` | byte-budget flushing incl. one oversized record alone; zero budget = unlimited |
| `redact/redact_extra_test.go` | grouped-card cases, long-ID false-positive guards, realistic mixed lines, key shortcut, **`FuzzRedactString`** (no panic; a planted `token=SECRET` never survives whatever follows) |
| `normalize/normalize_extra_test.go` | trace-ID forms (snake/camel/dotted, case, 31/33 hex, all-zero), key precedence, attribute truncation, **`FuzzNormalizeApply`** (ID/attribute invariants) |
| `config/config_extra_test.go` | negative vs zero `RETRY_MAX`; stable error order |

Not added: a goroutine-leak test for the full pipeline (idle HTTP connections and `httptest` internals make it
flaky without a compiler to tune it). `Exporter.Close()` was added to make one possible.

## 5. Benchmark

**NOT RUN. No numbers are reported; none were measured.** Run `make bench`. Expected hotspots, from reading:
`json.Unmarshal` into a struct with `time.Time` (parse), `json.NewDecoder` into `map[string]any` (normalize), three
map allocations per record, and regex work in redact for any string that passes a prefilter (bodies mentioning
password/token/key, or containing `@`, `://` or 13+ digits). Flag anything above ~50 us/record.

## 6. Evidence actually obtained (executed)

| What | Result |
|---|---|
| `sh -n gen-certs.sh`, then ran it with real `openssl` | PASS: CA, server, client certs and a 64-char token with no trailing newline; re-run is idempotent |
| `openssl verify -purpose sslserver/sslclient` | PASS both |
| Server cert SAN | PASS: `DNS:otel-collector, DNS:localhost` |
| mTLS handshake via `openssl s_server -Verify` / `s_client` | PASS with client cert; **rejected with `alert handshake failure` without it**; `hostname mismatch` for a wrong name. This tests the cert material, **not** the OTel Collector |
| YAML/JSON parse of compose, collector, loki, prometheus, alerts, grafana provisioning, dashboard | PASS (syntax only; not validated against each tool's schema) |
| Python port of redaction rules: all 13 existing table cases + 4 new card cases + 11 false-positive guards | PASS, with and without prefilters |
| Randomized: 60,000 adversarial strings, hinted vs unhinted redaction | 0 differences; 0 cases where a regex matched but its hint said no |
| Randomized: 200,000 key names vs the sensitive-key shortcut; `TestKeyMatching` table | 0 violations; table matches |

The Python port is evidence about the algorithm only. Python `re` and Go RE2 differ in edge cases, and none of this
says the Go compiles.

## 7. Step 3: end-to-end (Docker NOT available)

| Check | Status |
|---|---|
| Agent container healthy | NOT RUN |
| Collector accepts mTLS+token, rejects no cert / wrong token | NOT RUN (cert material verified with openssl only) |
| `demo-app` logs in Loki with service.name, container.name, severity | NOT RUN |
| `hunter2` / `jane@example.com` never in Loki | NOT RUN (unit/e2e tests assert it for the exporter payload, also NOT RUN) |
| `obs_agent_*` in Prometheus; dashboard panels have data; `alerts.yml` loads | NOT RUN |
| Backend outage 1-2 min; `docker kill`; log rotation; SIGTERM drain | NOT RUN |
| `otelcol-contrib validate`, `promtool check`, `loki -verify-config` | NOT RUN (binaries absent) |

Config review by reasoning against the pinned versions (collector contrib 0.104.0, Loki 3.1.0, Prometheus 2.54.1,
Grafana 11.2.0). **Unverified recollection of those versions' docs, not tested:**
- `bearertokenauth` `filename`, `receivers.otlp.protocols.http.max_request_body_size`, `tls.client_ca_file`,
  `otlphttp` to `http://loki:3100/otlp` (appends `/v1/logs`), `limits_config.allow_structured_metadata`,
  `volume_enabled`, `compactor.delete_request_store: filesystem`: all believed valid for those versions.
- Not sure whether the extension trims a trailing newline in the token file; the script writes none.
- Loki maps `service.name` and `container.name` to index labels by default (`service_name`, `container_name`);
  severity is stored as structured metadata, so the log queries should confirm the field names.
- Image tags were **not bumped**: I cannot look up current releases offline and will not invent versions. They are
  about two years old by the current date; bumping is a deliberate follow-up with the e2e run.

## 8. Step 4: known limitations

| Item | Status |
|---|---|
| Checkpoint = lines handed to the pipeline, not acked; queue lost on crash | Documented (README); unchanged |
| No disk buffer; Docker 16 KiB split records | Documented; unchanged |
| Root + `cap_drop: ALL` reading logs | Reasoned: uid 0 owns the 0640 files and the 0710 directory, so no capability is needed on a normal host; `DAC_READ_SEARCH` needed with userns-remap/rootless. NOT RUN on a real host |
| One shared token = one tenant | Documented; unchanged |
| TLS min version | 1.2 (1.3 suggested); client cert reloaded per handshake |
| Secrets in logs/`Summary()` | Read: token only shown as `(set)`; no log line prints a token; reviewed by reading only |
| Token file perms | Dev script uses 0644 by design; production guidance in README |
| Health endpoint | Loopback by default; warning if not |
| Request size limits | Agent caps batches at ~4 MiB; collector 8 MiB |
| Unbounded attributes/lengths | JSON path caps 64 attrs x 4096 B; body bounded by `OBS_MAX_LINE_BYTES`; resource attributes are a fixed set |

## 9. What remains, prioritized

1. **Run `make test`, `make flaky`; fix compile/vet/gofmt findings** (highest probability of needing work: the new
   test files and `redact.go`/`batch.go` changes). Delete a broken `*_extra_test.go` rather than blocking on it.
2. **Run the compose stack end to end** (Step 3 in full) and `otelcol validate` / `promtool` / `loki -verify-config`.
3. Run `make bench` and `make fuzz`; investigate anything over ~50 us per record.
4. Multi-line/split secrets (PEM bodies, 16 KiB splits) are not redacted; consider per-container line state.
5. Whole-batch drop on a single 4xx (old or oversized entry); consider splitting a rejected batch.
6. Decide on a disk buffer and zero-loss expectations; checkpoint after ack.
7. Bump image tags and re-verify option names; production PKI, key permissions, per-environment authorization.
8. Pino/bunyan numeric levels; wildcard support in include/exclude lists (currently exact match only).

## 10. Follow-up validation (2026-10-09)

The repository was subsequently evaluated on Windows with Go 1.22 and the Docker Compose CLI available:

| Check | Result |
|---|---|
| `go test -count=1 ./internal/investigator ./cmd/investigator` | PASS |
| `go build ./...` | PASS |
| `go vet ./...` | PASS |
| `go test -count=1 ./...` | Most packages PASS; three existing `internal/source` tests fail because Windows prevents renaming/removing log files while the tailer has them open (`TestResumeAfterRotationWhileAgentWasDown`, `TestRemovedContainerStopsTailerAndDropsCheckpoint`, `TestRotationDoesNotLoseOrDuplicate`) |
| `go test -race` | NOT RUN: CGO is disabled and no C compiler is available |
| Default and `--profile investigator` Compose `config --quiet` | PASS |
| Compose container runtime / live Loki, Prometheus, or LLM requests | NOT RUN |

The investigator adds no third-party Go modules. Its tests use local HTTP test servers and cover input validation,
fixed/safe query construction, source failures, redaction, evidence references, duplicate IDs, concurrency,
provider timeout/invalid responses, file persistence/restart recovery, API authentication and health endpoints.
