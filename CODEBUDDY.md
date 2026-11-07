# CODEBUDDY.md

This file provides guidance to CodeBuddy Code when working with code in this repository.

## Project overview

`ledger` is an intelligent financial-report analysis application. A Go backend (DDD + ports-and-adapters) ingests financial reports (PDF/Excel/Word/text), parses them into structured statements (balance sheet / income statement / cash-flow statement + notes), maps report lines to a standard Chart of Accounts (COA), computes financial indicators, and exposes the results via REST + SSE. On top of that it runs a RAG + ReAct agent platform (configurable agents, knowledge bases with pgvector, streaming Q&A, async "digital employee" analysis tasks). A Vue 3 SPA in `frontend/` consumes the API.

Detailed design rules live in [`guidance.md`](guidance.md); the user-facing README has deployment/API reference. This file is the quick orientation for editing code. Deeper background: `docs/PRD-智能财务报告分析平台.md` (product scope), `docs/spec-标准科目表与指标定义.md` (COA + indicator catalog).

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

### Configuration

Config is loaded **exclusively from environment variables** (`internal/infrastructure/config`). `configs/config.example.yaml` is a hand-maintained reference of keys/defaults — the app never parses it; adding a setting means editing both `config.go` and that file. One exception: `UPLOAD_DIR` (local file-store root) is read directly via `os.Getenv` in `providers.go` and is absent from both — `scripts/dev.sh` defaults it to `.dev/uploads`.

Required to run: `DATABASE_DSN`, `AUTH_SECRET` (token signing; there is an insecure built-in default, always override it). `HTTP_ADDR` defaults to `:8080`, `AUTH_TOKEN_HOURS` to 168. Other settings that matter when debugging behavior:

- `AUTO_MIGRATE=true` → creates/updates tables, standard COA accounts, cascades, and legacy-owner backfill. Builtin tools and the two builtin agents (`财务报告问答助手`, `财务分析数字员工`) are seeded by `seed()` in `providers.go` at startup, **independently** of `AUTO_MIGRATE` (skipped if rows already exist).
- `VECTOR_DIMENSION` (default 1536) must equal the embedding model's dimension; changing it requires rebuilding `knowledge_vectors`. The pgvector extension is created on first vector write (`CREATE EXTENSION IF NOT EXISTS vector`), so the DB user may need pre-provisioned extension rights.
- `DEFAULT_KB_ID` / `DEFAULT_KB_NAME` → knowledge base that report indexing targets; resolved by name (and auto-created) when the ID is empty.
- `REPORT_WORKERS`, `REPORT_JOB_MAX_ATTEMPTS`, `REPORT_JOB_LEASE_SECONDS`, `ANALYSIS_WORKERS` → background worker concurrency and job retry/lease policy.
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

- **domain/** never imports infrastructure, `net/http`, or third-party SDKs. It defines ports (interfaces) where it needs collaborators. `internal/domain/ddd/` holds the shared kernel (`EventBus`, `DomainEvent`, `OwnerID`, Ref value objects). Ports and cross-aggregate domain services sit in a per-context `service/` sub-package: `report/service` (`Parser`, `Extractor`), `knowledge/service` (`Reader` + `ReaderRegistry`, `Chunker`, `Embedder`, `Retriever`), `conversation/service` (context compression).
- **infrastructure/** implements those ports; one package per adapter: `persistence` (GORM repos + `migrate.go`; its `report` sub-package holds `repository` / `run_repository` / `snapshot_repository` (the `v_fact_effective` view) / `note_repository` / `row_mapping_repository` / `fact_override_repository` / `trace_repository` / `period_repository` / `job_repository`), `vectorstore` (pgvector), `llm`/`embedding`/`rerank`, `parser`/`excel`/`extractor`/`chunker`, `documentreader` (one reader per document source kind — report / file / url — with `ssrf.go` guarding outbound URL fetches), `toolhandler`, `eventbus`, `eventhub`, `filestore`, `auth`/`password`, `config`, `idgen`.
- **application/** is organized by use case (one file per use case, DTOs alongside): `agent`, `analysis`, `coa`, `conversation`, `export`, `indicator`, `knowledge`, `modelconfig`, `qa`, `report`, `tool`, `user`. It only orchestrates; no business rules. `export` builds a format-agnostic workbook (cells/rows); `infrastructure/excel` renders it to xlsx.
- **interfaces/http/** is Gin routes + handlers; `interfaces/job/` holds background workers. Routes are mounted under `/api`; everything except `/auth/register`, `/auth/login` (and `/healthz` at root) is behind `AuthMiddleware`. `ports.go` holds the layer-local interfaces a handler needs (e.g. `FileStore`), the `{data}` / `{error}` envelope helpers, and the single place mapping domain `ErrNotFound` sentinels to `404` — add new sentinels there.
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
| `user` | User identity + auth tokens (HMAC-signed) | `User` |

**Config vs runtime separation**: `agent`/`tool`/`modelconfig` are low-frequency, versioned config aggregates; `conversation`/`analysis` are high-frequency, disposable runtime aggregates. The two groups never embed each other — they reference only by ID / Binding / Ref.

**report vs knowledge**: `report` is the business object (content); `knowledge` is the technical capability (vector index). Do not collapse these two. Note the actual coupling: `Report` records a `ReportUploaded` event, but indexing is **not** driven by that event — the report job pipeline calls the `ReportIndexer` port (implemented by knowledge's `IndexReportUseCase`). Only `ModelConfigUpdated` and `AgentPublished` currently have EventBus subscribers; check `providers.go` before assuming an event has a consumer. (`README.md`'s 核心流程 section still describes `ReportUploaded`-driven indexing — that wiring no longer exists; trust `providers.go` over the README.)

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
(`ScalesWithUnit`).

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
- `views/` mirrors the backend modules (reports, knowledge, agents, conversations, analysis, indicators, tools, modelconfigs, auth); `stores/` caches agent and model-config dropdowns, auth state, and the dynamic breadcrumb leaf (`breadcrumb.ts`, set by detail pages once the real name is loaded).

## Testing

Tests are colocated as `*_test.go` next to the code. Coverage exists for: `cmd/api/providers_test.go`, domain `agent`/`report`/`modelconfig`/`indicator`/`runtime`, application `coa`/`indicator`/`knowledge`, infrastructure `auth`/`embedding`/`llm`/`rerank`/`parser`/`excel`/`extractor`/`documentreader`/`eventhub`, plus domain `knowledge/service`, and persistence `coa`/`report`.

Real-Postgres tests are **env-gated and skip silently** when the DSN is absent, so a green `go test ./...` does not prove the DB paths ran:

```bash
COA_TEST_DSN='postgres://user:pass@127.0.0.1:5432/coa_verify?sslmode=disable' go test ./internal/infrastructure/persistence/coa/...
REPORT_TEST_DSN='postgres://user:pass@127.0.0.1:5432/report_verify?sslmode=disable' go test ./internal/infrastructure/persistence/report/...
```

## Data isolation

All business entities (reports, knowledge bases/docs, agents, conversations, analysis tasks, model configs, custom tools) carry a `user_id`; repositories filter by the token's current user, so cross-user access returns `404`. Shared and immutable across users: the builtin tools and builtin agents seeded at startup (`user_id` empty, source `builtin`, not editable/toggleable/deletable) and legacy system-default model configs (not editable, not activatable). `eventhub` subscriptions are owner-scoped for the same reason.

## Repo hygiene note

`api` and `depsgen` at the repo root are checked-in compiled binaries (tens of MB), not directories — do not mistake them for source, and avoid committing rebuilt copies.
