# CODEBUDDY.md

This file provides guidance to CodeBuddy Code when working with code in this repository.

## Project overview

`ledger` is an intelligent financial-report analysis application. A Go backend (DDD + ports-and-adapters) ingests financial reports (PDF/Excel/Word/text), parses them into structured statements (balance sheet / income statement / cash-flow statement + notes), maps report lines to a standard Chart of Accounts (COA), computes financial indicators, and exposes the results via REST + SSE. On top of that it runs a RAG + ReAct agent platform (configurable agents, knowledge bases with pgvector, streaming Q&A, async "digital employee" analysis tasks). A Vue 3 SPA in `frontend/` consumes the API.

Detailed design rules live in [`guidance.md`](guidance.md); the user-facing README has deployment/API reference. This file is the quick orientation for editing code. Deeper background: `docs/PRD-智能财务报告分析平台.md` (product scope), `docs/spec-标准科目表与指标定义.md` (COA + indicator catalog), and the milestone plans in `docs/plan-*.md` (report storage refactor, parse observability, investor module — these carry the acceptance lists).

## Commands

Backend (run from repo root, Go 1.24+):

```bash
go build ./...              # compile everything
go vet ./...                # static checks
go test ./...               # all tests
go test ./internal/domain/report/...        # one package / subtree
go test ./internal/domain/report -run TestReport -v   # single test by name
go run ./cmd/api            # start API on :8080 (needs env vars, see below)
```

Local dev one-liner (`scripts/dev.sh`) starts a Postgres container + the API with [air](https://github.com/air-verse/air) hot-reload (config in `.air.toml`, build artifacts in `.dev/`):

```bash
./scripts/dev.sh               # Postgres + API (hot-reload)
./scripts/dev.sh --web        # also start frontend Vite dev server (:5173)
./scripts/dev.sh --no-db      # use an external DATABASE_DSN, skip Postgres
./scripts/dev.sh --no-reload  # plain `go run`, no air
```

The script sources `.env` from the repo root (copies from `.env.example` if missing). Explicitly exported env vars win. If `DATABASE_DSN` is unset it is assembled from `POSTGRES_*`. Default upload dir is `.dev/uploads`.

Frontend (in `frontend/`):

```bash
npm install
npm run dev       # Vite dev server, proxies /api -> :8080 (override with VITE_PROXY_TARGET)
npm run build     # vue-tsc --noEmit type check + vite build -> dist/
npm run preview
```

There is no frontend test or lint script — `npm run build`'s type check is the only static gate. Full stack via Docker (`docker-compose.yml`: `db` on `pgvector/pgvector:pg16`, `api`, `web`; Dockerfiles in `deploy/docker/`, nginx config in `deploy/nginx/`); it reads `.env`, so `cp .env.example .env` first:

```bash
docker compose up -d --build
```

### Configuration

Config is loaded **exclusively from environment variables** (`internal/infrastructure/config`). `configs/config.example.yaml` is a hand-maintained reference of keys/defaults — the app never parses it; adding a setting means editing both `config.go` and that file. One exception: `UPLOAD_DIR` (local file-store root) is read directly via `os.Getenv` in `providers.go` and is absent from both — `scripts/dev.sh` defaults it to `.dev/uploads`.

Required to run: `DATABASE_DSN`, `AUTH_SECRET` (token signing; there is an insecure built-in default, always override it). `HTTP_ADDR` defaults to `:8080`, `AUTH_TOKEN_HOURS` to 168. Other settings that matter when debugging behavior:

- `AUTO_MIGRATE=true` → creates/updates tables, standard COA accounts, cascades, and legacy-owner backfill. Builtin tools and the two builtin agents (`财务报告问答助手`, `财务分析数字员工`) are seeded by `seed()` in `providers.go` at startup, **independently** of `AUTO_MIGRATE` (skipped if rows already exist).
- `VECTOR_DIMENSION` (default 1536) must equal the embedding model's dimension; changing it requires rebuilding `knowledge_vectors`. The pgvector extension is created on first vector write (`CREATE EXTENSION IF NOT EXISTS vector`), so the DB user may need pre-provisioned extension rights.
- `DEFAULT_KB_ID` / `DEFAULT_KB_NAME` → knowledge base that report indexing targets; resolved by name (and auto-created) when the ID is empty.
- `REPORT_WORKERS`, `REPORT_JOB_MAX_ATTEMPTS`, `REPORT_JOB_LEASE_SECONDS`, `ANALYSIS_WORKERS`, `INVESTOR_WORKERS` → background worker concurrency and job retry/lease policy.
- `WEB_SEARCH_ENDPOINT`/`WEB_SEARCH_API_KEY` and `SQL_DSN` → back the `web_search` and `sql_query` tools; empty values leave them non-functional.

LLM / embedding / rerank model connections are **not** env-configured — add them at runtime via the "model configs" API and activate one per usage (chat/embedding/rerank). The service starts without models configured; RAG/Q&A/summarization degrade (compression falls back to truncation).

## Architecture

Strict layered dependency direction (dependency inversion):

```
interfaces (HTTP)  ->  application (use cases)  ->  domain (aggregates + ports)
                                                         ^
                                                         | implements ports
                                                  infrastructure (adapters)
```

- **domain/** never imports infrastructure, `net/http`, or third-party SDKs. It defines ports (interfaces) where it needs collaborators. `internal/domain/ddd/` holds the shared kernel (`EventBus`, `DomainEvent`, `OwnerID`, Ref value objects). Ports and cross-aggregate domain services sit in a per-context `service/` sub-package: `report/service` (`Parser`, `Extractor`), `knowledge/service` (`Reader` + `ReaderRegistry`, `Chunker`, `Embedder`, `Retriever`), `conversation/service` (context compression), `investor/service` (`NarrativeGenerator`, the port the analysis artifact uses instead of `AgentExecutor`).
- **infrastructure/** implements those ports; one package per adapter: `persistence` (GORM repos + `migrate.go`; its `report` sub-package holds `repository` / `run_repository` / `snapshot_repository` (the `v_fact_effective` view) / `note_repository` / `row_mapping_repository` / `fact_override_repository` / `trace_repository` / `period_repository` / `job_repository`), `vectorstore` (pgvector), `llm`/`embedding`/`rerank`, `parser`/`excel`/`extractor`/`chunker`, `documentreader` (one reader per document source kind — report / file / url — with `ssrf.go` guarding outbound URL fetches), `toolhandler`, `narrative` (fixed-prompt completion for investor artifacts), `eventbus`, `eventhub`, `filestore`, `auth`/`password`, `config`, `idgen`.
- **application/** is organized by use case (one file per use case, DTOs alongside): `agent`, `analysis`, `coa`, `conversation`, `export`, `indicator`, `investor`, `knowledge`, `modelconfig`, `qa`, `report`, `tool`, `user`. It only orchestrates; no business rules. `export` builds a format-agnostic workbook (cells/rows); `infrastructure/excel` renders it to xlsx.
- **interfaces/http/** is Gin routes + handlers; `interfaces/job/` holds background workers. Routes are mounted under `/api`; everything except `/auth/register`, `/auth/login` (and `/healthz` at root) is behind `AuthMiddleware`. `ports.go` holds the layer-local interfaces a handler needs (e.g. `FileStore`), the `{data}` / `{error}` envelope helpers, and the single place mapping domain `ErrNotFound` sentinels to `404` — add new sentinels there. `router.go` is the authoritative route list: the README's HTTP API tables cover only part of the surface (they omit `DELETE /reports/:id`, `statement-overrides`, `parsed`, `raw`, `extract`, `mappings`, `export`), so read the router rather than the README when wiring a client.
- **cmd/api/** is the only composition root: `main.go` builds the dig container, `providers.go` declares every constructor and the **only** place that knows "who implements whom, who subscribes to what". All domain-event subscriptions and startup seeding live here.
- **pkg/** holds generic utilities (`clock`, `idgen`) shared by all layers.

### Bounded contexts (under `internal/domain/`)

| Context | Responsibility | Aggregate root |
| --- | --- | --- |
| `report` | Upload, parse (extract 3 statements + notes into an immutable `ParseRun`), human overrides of fact values, report `Job` queue (parse/index) | `Report`, `ParseRun`, `Job` |
| `coa` | Standard Chart of Accounts; map report lines -> standard accounts (auto-match at parse time; the result is persisted on `Row`, so there is no separate override aggregate) | `Account`, `Mapping` |
| `indicator` | Indicator definitions, expression evaluation, computed results with `Reason` for missing values | `Definition` |
| `knowledge` | Knowledge base, documents (source kinds report / file / url), chunks, embeddings, semantic retrieval (RAG) | `KnowledgeBase`, `Document` |
| `agent` | Agent config: system prompt + skills + tools + model + KBs; versioned, publish/rollback | `Agent` |
| `conversation` | Conversation, turns, messages, context compression (Truncation / Summarizing / SlidingWindowSummary) | `Conversation` |
| `analysis` | Async "digital employee" analysis tasks (queued -> running -> succeeded/failed) | `AnalysisTask` |
| `tool` | Tool definition + handler registry (builtin: calculator/http_request/web_search/sql_query) | `Tool` |
| `modelconfig` | Model connection config per usage (chat/embedding/rerank); activate one per usage | `ModelConfig` |
| `runtime` | Cross-context domain services: RAG pipeline, `AgentExecutor` (ReAct loop), `QAAssistant`, `DigitalEmployee` | — (services) |
| `investor` | Stock registry (标的) + industry dictionary, per-user ownership, the per-stock period series and derived conclusions, plus immutable analysis artifacts (payload + optional LLM narrative, revisioned) for both stocks and industry cross-sections; financial data itself is *not* here — it stays in `report` | `Stock`, `AnalysisRun` |
| `user` | User identity + auth tokens (HMAC-signed) | `User` |

**Config vs runtime separation**: `agent`/`tool`/`modelconfig` are low-frequency, versioned config aggregates; `conversation`/`analysis` are high-frequency, disposable runtime aggregates. The two groups never embed each other — they reference only by ID / Binding / Ref.

**report vs knowledge**: `report` is the business object (content); `knowledge` is the technical capability (vector index). Do not collapse these two. Note the actual coupling: `Report` records a `ReportUploaded` event, but indexing is **not** driven by that event — the report job pipeline calls the `ReportIndexer` port (implemented by knowledge's `IndexReportUseCase`). Only `ModelConfigUpdated` and `AgentPublished` currently have EventBus subscribers; check `providers.go` before assuming an event has a consumer. (`README.md`'s 核心流程 section still describes `ReportUploaded`-driven indexing — that wiring no longer exists; trust `providers.go` over the README.)

**investor vs report**: `investor` owns only the *relationship* (which stock a user tracks, which
industry it belongs to, tags); every number still comes from `report`. The join key is
`ddd.StockCode` — `report_reports.stock_key` is written normalized at upload time, so a stock's
report series is an exact match on that column, never a `ILIKE` over names/codes (a fuzzy hit
would silently splice two companies into one series). Read-side is the separate port
`report.StockRepository` (`ListByStock` / `ListStocks`) rather than methods on `report.Repository`,
so the seven test fakes of that interface stay untouched. `investor_industries` is a global
dictionary like `dim_period` — it has no `user_id`, and `SeedIndustries` only upserts (user-created
`standard=custom` rows share the table). `investor_stocks.industry_code` is `NULL` for 未归类, not `''`,
because the FK parent has no empty-code row.

**investor series and conclusions**: `application/investor/collect.go`'s `SeriesCollector` is the
module's single data entry point (the overview endpoint now, M3's analysis artifacts later):
`ListByStock` → per report `snapshots.Load` → `EvaluateSnapshot` → one candidate per period
column, then one point per year. Rules to know before touching it: the series' year range comes from
**primary** (本期) columns and comparative columns only fill interior gaps — with an exception when
there is exactly one primary year, otherwise a user who uploaded a single annual report could never
get a second point and never a trend. `anchorStatement` prefers the income statement because a
balance sheet only carries `instant` and cannot tell a 2024 annual from a 2024 Q3; amounts are matched
by `(year, duration)` because `fy(2024)` and `instant(2024-12-31)` are different `dim_period` rows;
evaluating a comparative column rebuilds the snapshot via `shiftSnapshotToYear` (`EvaluateSnapshot`
only reads ordinal 0) and drops tables with no data for that year, or the stale ordinal-0 column
would be counted as current. Every dropped report is reported in `Excluded` with a machine-readable
reason — never silently. `domain/investor/analysis.go`'s `Analyze` derives conclusions from the
series (trend / quality / capital-return / risk) as pure functions returning `{code, level, message, evidence[]}`;
thresholds are constants in that file, and it never emits buy/sell advice.
`GET /api/investor/stocks/:code/overview` returns points + excluded + warnings + conclusions
synchronously, and the offline analysis artifact uses the same collector so the page and the artifact
cannot disagree.

**investor analysis artifacts**: `AnalysisRun` (`domain/investor/run.go`, table
`investor_analysis_runs`) is an immutable artifact: `payload` / `fingerprint` / `revision` are frozen
at `Create`, only status and narrative columns are updatable, and `Update`'s SQL column list enforces
that even if the aggregate is mutated in Go. Rules that are easy to break:

- **Numbers are computed at submit time, not in the worker.** Reuse is keyed on
  `Payload.Fingerprint()` (sha256 of deterministic `json.Marshal`), and the fingerprint only exists
  after the payload is built — deferring collection to the worker would create a revision before it
  can decide there is nothing new.
- **`Fingerprint` covers `Conclusions`, not just numbers.** `NewStockPayload` folds `Analyze(series)`
  in, so the same numbers with different conclusions cannot be silently reused.
- **`narrativeErr` never changes the status.** A model failure leaves the run `succeeded` with a
  complete payload; user-visible retry of the prose means submitting a new revision.
- **`includeNarrative` is persisted intent**, so a run submitted with it off stays off even if a
  model is configured before the worker picks it up. The column default is `false` because GORM
  omits zero-value bools on `Create` — a `true` default would silently flip it on.
- **The narrative must not go through `AgentExecutor`.** `infrastructure/narrative/generator.go`
  does one deterministic completion against a fixed four-section prompt (`promptVersion` is stored
  on the row); tools + ReAct would let the model fetch its own numbers and the payload would stop
  being the only source.
- **Retention is permanent, append-only** (plan §12 decision 4): no TTL, no cascade delete, list
  defaults to the latest revision per subject, `?all=true` opts into history.
- `interfaces/job/investor_worker.go` claims with `FOR UPDATE SKIP LOCKED` under
  `ddd.WithOwner(run.OwnerID())`; `INVESTOR_WORKERS` (default 2) sets concurrency.

**investor industry cross-section**: M4's industry branch is built on
`domain/investor/cross_section.go` (pure functions) + `application/investor/industry.go`
(`IndustryCollector`) + `industry_overview.go` (sync overview + DTOs). Rules that are easy to break:

- **The cross-section period is a `dim_period.Label`, matched exactly.** `fy(2024)` and
  `instant(2024-12-31)` are different rows; matching by year would compare a balance sheet with an
  income statement. `SelectCrossSectionPeriod` picks the **mode** of each peer's latest `fy` (ties →
  later label) and `?period=` overrides it.
- **Exclusions are peer-level, not report-level.** `CrossSection.Registered() = SampleSize +
  len(Excluded)` must equal the number of registered stocks, so several report-level reasons collapse
  onto one via `exclusionPriority` (unhealthy → currency → not parsed → … → superseded). Report every
  exclusion; never drop a peer silently.
- **A missing indicator does not exclude a peer.** It leaves that one distribution/ranking
  (`Participants` records how many peers had the value) but stays in every other indicator.
  `MinPeerSamples = 5` gates the quantiles/ranking per indicator; below it the item ships with
  `Distribution == nil` and the section carries an `insufficient_samples` warning.
- **Ranking is competition ranking** (3,3,5 — ties share a rank, the next one skips),
  `percentile = (n-rank)/(n-1)`, `nil` when `n == 1`. Quantiles use linear interpolation.
- **`Scale` and `Concentration` are `fy`-only**; only CR4/HHI additionally require ≥ 5 members with
  positive revenue. HHI is 0..1 (not ×10000). Scale has no sample gate — a sum needs no peers.
- **`Payload.IsEmpty()` is kind-aware**: an industry payload is empty only when `SampleSize == 0`,
  never by `len(Points)` (industry payloads have no points at all). `Payload()` deep-clones
  `CrossSection` so a read artifact cannot be mutated in place.
- **Industry subject codes never go through `ddd.ParseStockCode`** (`801010` is not a stock code);
  the branch trims, then validates against the industry dictionary (`ErrIndustryNotFound` → 404).
- **Industry and stock narratives use different prompts and versions** (`narrative-v1` vs
  `narrative-v2-industry`, selected together by `promptFor(kind)` in
  `infrastructure/narrative/generator.go`). Reusing the stock four sections makes the model look for
  a 期间序列 that industry payloads do not have and answer 「数据不足」 throughout.
- `StockQuery.IndustryCodes` (persistence: `industry_code IN ?`) fetches 「industry + all
  descendants」 in one query; `IndustryCollector.industryCodes` walks `parent_code` because
  user-created `custom` nodes can hang off any node even though the SW seed is level-1 only.

**Indicator evaluation split**: `indicatordomain.EvaluateSnapshot` is the pure domain function that
holds the non-copyable semantics (statement traversal order first-wins, `PeriodAt(0)`/`PeriodAt(1)`
matrix lookup, coverage counting only `must` accounts); `application/indicator/compute.go` only adds
call context (`ReportID`/`Scope`) and code filtering. `application/indicator/equivalence_test.go`
freezes the pre-extraction implementation as an in-test oracle (`legacy*`, own matrix type, no
references to the new symbols) and diffs marshalled JSON over the `compute_test.go` fixtures —
change the fixtures' expectations when semantics move, never the oracle.

**Document sources**: a knowledge `Document` carries a `SourceRef` (`knowledge.SourceReport` / `SourceFile` / `SourceURL`). `AddDocumentUseCase` takes the text directly when supplied, otherwise resolves it through the `DocumentReader` port, whose implementation is `knowledge/service.ReaderRegistry` routing by kind — so a new source type means one reader in `infrastructure/documentreader` plus one registration in `provideDocumentReader`.

**Report status lifecycle**: `uploaded` → `parsing` → `parsed` | `failed` (plus `archived`). Parse/index jobs are separate `Job` rows (`parse`, `index`) that move `queued` → `running` → `done`/`failed`, with attempts and lease-based requeue on worker crash.

**Upload dedupe**: `POST /api/reports` hashes the file bytes (SHA-256, `domain/report.Checksum`) and
stores it as `report_reports.source_checksum`, unique per user — the index is partial
(`WHERE source_checksum <> ''`) because legacy rows and empty uploads carry `''` and must not
collide with each other. `UploadReportUseCase.Execute` looks the checksum up first and, on a hit,
returns the existing `reportId` **together with** `ErrDuplicateReport`; that pairing is deliberate
(it is not a failure, but the caller must not treat it as a fresh upload). The handler then
deletes the file it already wrote (the file store names files by UUID, so this can never hit the
existing report's file) and answers `200 {reportId, duplicate: true}`. `Repository.Save` pins
`OnConflict` to the `id` column: with no conflict target Postgres folds *any* unique violation
into a `DO UPDATE`, which would silently overwrite the report that was already there.

**Parse output storage (the core of the `report` context)**: every parse/extract appends an
immutable `ParseRun` (`revision` ascending, old runs and their facts/notes/checks are kept),
never overwrites. Structure: `report_parse_runs` → `report_statement_headers` (one per
kind+scope, holds `unit_factor`, currency, extra columns) → `report_fact_rows` (row identity +
persisted line→account mapping) → `report_facts` (long table: `(account_code, period_id,
sort_order)` → value), plus `report_checks` (persisted cross-statement checks) and
`report_notes` (notes belong to a run). Periods are a shared dimension (`dim_period`).
Reads go through the `v_fact_effective` view, which is the **only** place the three merge
layers live: run-in first non-null by `sort_order` → run-across by `revision desc` → manual
override (`report_fact_overrides`). Application code consumes a single `ReportSnapshot`
(`domain/report/snapshot.go`) and must not re-implement merging. Values are stored in 元 while
`raw_value` keeps the disclosed unit; `IS.EPS.BASIC`-style per-share codes are exempt
(`ScalesWithUnit`). Only `succeeded` runs feed the view — a failed run may have written half its
rows, and letting it merge would leak partial values into indicators; facts with no account
(placeholder rows for unmapped lines) stay in the table for the detail/mapping panels but never
enter a formula.

**Manual override keying** (`application/report/statement_override.go`): overrides are keyed by
`(report, scope, account_code, period_id)` — `scope` is only consolidated/parent (the statement
kind is implied by the account), and deliberately **not** by run or row number, so a re-parse
cannot move a correction onto a different line. The HTTP body is still row-oriented
(`PUT /api/reports/:id/statement-overrides` with `statementId` + `sortOrder` cells, values in the
disclosed unit); the use case resolves the row to account+period and scales by the header
`unit_factor` before storing 元. The view tests for the *existence* of the override row, not for a
non-null value, so `value = NULL` stays a deliberate "the analyst confirmed there is no number
here" instead of `coalesce`-ing back to the extracted value.

**Row provenance**: every extracted row carries a `RowSource` (`domain/report/row.go`: page,
table name, 1-based row index, original row text) so a number on the detail page can be traced
back to the source document. The chain is: `report.Table.Page` (`NewTableAt`; `NewTable` keeps
page 0 for Excel/Word/plain text, where the sheet or table caption is the locator) → filled by
the extractor into `reportservice.ExtractedItem.Source*` (`statementFromTable` joins cells with
" | "; the plain-text fallback fills only `SourceText`; the LLM path leaves it zero) →
`parseRunBuilder.buildRow` calls `row.SetSource` → persisted on `report_fact_rows`
(`source_page` / `source_table` / `source_row` / `source_text`) → `StatementItemDTO.Source`
(null when unknown) → `StatementTable.vue` popover + edit modal. Source belongs to the **row**,
not the fact: all facts of a row come from one source line, and `sort_order` joins them
unambiguously. It is evidence, not a cache — a re-parse rewrites it, so it must be captured at
extraction time rather than reconstructed later.

```text
domain/report:  Report · ParseRun(+ParsedStatement/Row/Fact/Note/Check) · Period · ReportSnapshot
ports:          Repository · RunRepository · SnapshotRepository · NoteRepository
                PeriodRepository · RowMappingRepository · FactOverrideRepository · TraceRepository · JobRepository
```

**Parse trace**: each processing attempt writes trace rows into `report_traces`, keyed by
`(report_id, seq)` with a `run_id` column identifying the attempt (port
`domain/report.TraceRepository`, helpers in `application/report/trace.go`, served at
`GET /api/reports/:id/trace?runId=`). `run_id` deliberately has **no FK** to
`report_parse_runs`: a failed attempt has traces but no run row, and that is exactly the log
worth reading. Traces are best-effort (the tracer logs and swallows its own failures) and are
**kept across attempts** — the detail page picks a run (`Runs` in the response, newest first,
failures flagged) instead of showing only the latest. Generation happens at the top of
`RunParseJobUseCase` / `RunExtractOnlyUseCase` and is threaded into
`ParseReportCommand.RunID` and `runWriter.save` via `tracer.scoped(runID)`, so a single
attempt's logs are never split across run ids.

Parsers and extractors also emit **progress** into the same table through
`reportservice.ProgressReporter` (attached to `ParseInput.Progress` /
`ExtractionInput.Progress`, so the port signatures never changed). The adapter is
`application/report/progress_sink.go`: it dedupes the same `(stage, key)` for 2 s, caps **info**
rows at 120 per attempt (one warn when the cap is hit), exempts warn/error from both gates, and
runs a 10 s heartbeat that writes through `context.WithoutCancel` so a cancelled job still leaves
a 「任务被中断」 line. The sink is stateful and **locked** — the heartbeat goroutine and the
business goroutine both write, so `TraceRepository.Append` takes a per-report advisory lock;
without it concurrent appends read the same `MAX(seq)` and collide on the primary key. Reads keep
both ends when a run exceeds the limit (head 20 + tail N-20) because the failure line is always
last. Progress rows are still best-effort: a full run never fails because tracing failed.

**Report processing pipeline** (background): `ReportWorker` (`interfaces/job/report_worker.go`) polls `report_jobs` and runs `JobParse` (parse document → extract statements + notes → append one `ParseRun`) or `JobIndex` (chunk + vectorize). `runWriter.save` (`application/report/parse_run.go`) is the **only** write path for parse output and it *returns* errors — after the storage refactor there is no second copy to fall back on, so a silent failure would surface as a report that parsed successfully and has no statements. `AnalysisWorker` (`interfaces/job/analysis_worker.go`) consumes `analysis` tasks (queued->running) and runs the `DigitalEmployee` domain service, which builds a conversation, splices in report text, and runs `AgentExecutor`.

**Two streaming/notification mechanisms, do not mix them**:

- `ddd.EventBus` (`infrastructure/eventbus`, in-memory) — domain events between bounded contexts, eventual consistency.
- `eventhub.Hub` (`infrastructure/eventhub`, in-memory, owner-scoped) — pushes report-job progress to the SPA over SSE at `GET /api/report-events`. Purely UI feedback; no business logic depends on it. Q&A streaming is separate again (`GET|POST /api/qa/ask/stream`).

### Cross-aggregate rules

- One transaction modifies exactly one aggregate. Cross-aggregate work uses domain services (read-many-write-one) or domain events (eventual consistency).
- Aggregates reference each other only by ID / Ref value objects — never object references.
- Domain events are recorded on the aggregate and published via `ddd.EventBus`; subscriptions are wired **only** in `cmd/api/providers.go`.

## Modeling conventions (from guidance.md — obey when generating code)

- **Domain layer**: aggregate root fields are private; expose accessors and domain behaviors only. Define ports (`Parser`, `Retriever`, `Chunker`, `Embedder`, `Handler`/`HandlerFactory`, `ClientPort`/`ClientFactory`) in the domain layer. Status transitions guarded by invariants; record domain events on state change.
- **Application layer**: package by use case, one file per use case, DTOs live with it. Only orchestrate; no business logic.
- **Infrastructure layer**: implements domain ports; repos implement domain repository interfaces; EventBus/Factory/Handler live here.
- **SSE streaming** (`internal/interfaces/http/sse/`): `Content-Type: text/event-stream`, `X-Accel-Buffering: no`, `Flush()` after each event, keep-alive comment heartbeat, detect `ctx.Done()` for client disconnect, and persist the final answer back to the `Conversation` when the stream ends.
- **Don't over-model**: a few fixed builtin tools can be value objects, not aggregate roots. Use a constructor directly when construction is simple; introduce a factory only when ID generation / multi-step assembly / multiple creation paths are needed.

## Frontend notes

- Vue 3 + TS + Vite + Pinia + Vue Router + Ant Design Vue 4. `/api` is proxied to the backend in dev (no CORS on the API); base path overridable with `VITE_API_BASE`.
- Response casing is inconsistent and intentional: **query** responses are PascalCase (`ReportID`, `Total`); **create/action** responses and request bodies are camelCase (`reportId`, `chunkCount`). Types in `frontend/src/types/index.ts`.
- SSE Q&A uses `fetch + ReadableStream` (`api/sse.ts`, not `EventSource`, which can't set headers/abort); report-job progress uses the same approach against `/report-events`. Unified `{data}/{error}` envelope is unwrapped in `frontend/src/api/client.ts`.
- `views/` mirrors the backend modules (reports, knowledge, agents, conversations, analysis, indicators, tools, modelconfigs, investor, auth); `stores/` caches agent and model-config dropdowns, auth state, and the dynamic breadcrumb leaf (`breadcrumb.ts`, set by detail pages once the real name is loaded).
- Shared UI lives in `components/` (`DataTable.vue` is the list primitive, `AsyncState.vue` the loading/empty/error wrapper, `StatementTable.vue` + `components/report/` the statement detail/edit surface, `PageHeader.vue`, `StatusTag.vue`, `AppBreadcrumb.vue`, `GlobalSearch.vue`, `MarkdownView.vue`); visual tokens and the Ant Design theme override sit in `design/` (`tokens.css`, `theme.ts`, `table.ts`); `utils/number.ts` and `utils/format.ts` hold the financial number/date formatting — reuse them instead of formatting inline.
- `views/investor/` + `components/investor/` (three pages: stock list, stock analysis, industry cross-section; `TrendChart.vue` is hand-written SVG, `NarrativePanel.vue` owns the 生成解读 submit/poll cycle for both kinds). **Indicator values from the investor API are already scaled by `Definition.Scale`** — `utils/investor.ts`'s `formatIndicator` is the only place that maps them to text, so never multiply by the definition's scale/100 again in a view.

## Testing

Tests are colocated as `*_test.go` next to the code. Coverage exists for: `cmd/api/providers_test.go`, domain `agent`/`report`/`modelconfig`/`indicator`/`runtime`, application `coa`/`indicator`/`knowledge`, infrastructure `auth`/`embedding`/`llm`/`rerank`/`parser`/`excel`/`extractor`/`documentreader`/`eventhub`, plus domain `knowledge/service`, and persistence `coa`/`report`.

Real-Postgres tests are **env-gated and skip silently** when the DSN is absent, so a green `go test ./...` does not prove the DB paths ran:

```bash
COA_TEST_DSN='postgres://user:pass@127.0.0.1:5432/coa_verify?sslmode=disable' go test ./internal/infrastructure/persistence/coa/...
REPORT_TEST_DSN='postgres://user:pass@127.0.0.1:5432/report_verify?sslmode=disable' go test ./internal/infrastructure/persistence/report/... ./internal/application/report/...
```

`REPORT_TEST_DSN` gates DB tests in **both** `persistence/report` and `application/report` (the run-writer and progress-sink integration tests). Sample-document parser tests are gated the same way by `SAMPLE_PDF` (path to a real PDF) in `infrastructure/parser`.
`INVESTOR_TEST_DSN` gates `internal/application/investor`'s `TestM1Acceptance`, which is the
executable form of the investor milestones' acceptance list (stock list report counts, industry
filter, `StockCode` normalization, cross-user isolation, delete-registration-keeps-reports), and the
SQL-semantics tests in `internal/infrastructure/persistence/investor` (revision unique index,
payload round-trip, `Update` column whitelist, succeeded-only fingerprint reuse, single claim,
`StockQuery.IndustryCodes` → `IN ?`, and the `NULL`-vs-empty-string 未归类 row):

```bash
INVESTOR_TEST_DSN='postgres://user:pass@127.0.0.1:5432/investor_verify?sslmode=disable' \
  go test ./internal/application/investor -run TestM1Acceptance -v
INVESTOR_TEST_DSN='postgres://user:pass@127.0.0.1:5432/investor_verify?sslmode=disable' \
  go test ./internal/infrastructure/persistence/investor -run TestAnalysisRepository -v
```

The investor module's other tests need no database: `go test ./internal/application/investor` covers
series assembly (`collect_test.go`, M2's five acceptance cases plus currency/granularity/restatement)
and artifact submit/run/get/list against in-memory fakes (`analysis_test.go`);
`go test ./internal/domain/investor` covers the derived conclusions (`analysis_test.go`) and the
`AnalysisRun` lifecycle + fingerprint (`run_test.go`); `go test ./internal/infrastructure/narrative`
checks that the prompt renders every payload number and pins the fixed four sections. The
dual-run gate guarding the `EvaluateSnapshot` refactor is
`go test ./internal/application/indicator -run TestEvaluateSnapshot -v`.

Report-read tests (indicators, detail, mappings, export) run against a `ReportSnapshot`; build the fixture with `domain/report/reporttest` (`reporttest.Snapshot(t, ...)`) rather than hand-assembling periods/rows/facts — the constructor handles unit scaling and override cells.

## Data isolation

All business entities (reports, knowledge bases/docs, agents, conversations, analysis tasks, model configs, custom tools) carry a `user_id`; repositories filter by the token's current user, so cross-user access returns `404`. Shared and immutable across users: the builtin tools and builtin agents seeded at startup (`user_id` empty, source `builtin`, not editable/toggleable/deletable) and legacy system-default model configs (not editable, not activatable). `eventhub` subscriptions are owner-scoped for the same reason.

## Repo hygiene note

`api` and `depsgen` at the repo root are checked-in compiled binaries (tens of MB), not directories — do not mistake them for source, and avoid committing rebuilt copies.
