# Repository Guidelines

Guidance for AI coding assistants working in `shinway`.

## Project Overview

`shinway` is a self-hosted, single-binary AI gateway written in Go 1.26 (module `github.com/shinmentakezo07/shinway/v7`). It exposes OpenAI (`/v1`), Claude (`/v1/messages`), Gemini (`/v1beta`), and Codex-shaped endpoints (plus aliases `/openai/v1`, `/backend-api/codex`) in front of OAuth CLI accounts (Codex, Claude, Gemini/Antigravity, Kimi, xAI, FreePi, DeepAI) and API-key providers (Gemini, Claude, Codex, xAI, NVIDIA, Zen, TokenRouter, OrcaRouter, OpenAI-compat, Vertex, Interactions).

Core capabilities:

- Protocol translation between OpenAI, Claude, Gemini, Codex, Antigravity, and Interactions formats.
- Credential pool with priority, weight, affinity, cooldown, retries, and model aliases.
- Hot config/auth reload, a React 19 management panel (`/management.html`), and a Bubble Tea TUI (`-tui`).
- C-ABI native plugins (shared libraries) extending executors, translators, models, auth, thinking, usage, routing, and management routes.
- Optional Postgres / object-store / Git config+token stores; SQLite + JSONL (+ Postgres mirror) usage persistence.
- Embeddable as a Go SDK under `sdk/*`. Older name: "CLI Proxy API" (release binaries/images still use `cli-proxy-api`).

Default port `8317`; health `GET /healthz`; panel `/management.html`.

## Architecture & Data Flow

Single request path:

```mermaid
flowchart LR
  C[Client] --> A[AuthMiddleware<br/>internal/api<br/>sdk/access]
  A --> H[Handlers<br/>sdk/api/handlers]
  H --> R[Plugin model router / interceptors<br/>internal/pluginhost]
  R --> M[Credential Manager<br/>sdk/shinway/auth]
  M --> E[Provider Executor<br/>internal/runtime/executor]
  E --> T[Translator<br/>sdk/translator]
  T --> U[Upstream API]
  U --> T2[Response translation]
  T2 --> U2[Usage sinks<br/>internal/usagestore]
```

Key modules and flow:

- **Bootstrap** — `cmd/server/main.go`. Loads plugins early (they can add CLI flags), loads `.env` from the **current working directory**, selects config backend (see Config below), registers store/access providers/usage store, then builds `sdk/shinway.Builder` → `Service.Run`. Runs login flows, TUI, or the server.
- **Service wiring** — `sdk/shinway/builder.go` (`NewBuilder`, `WithConfig`, `WithConfigPath`, `WithCoreAuthManager`, `WithPluginHost`, `WithServerOptions`, `WithLocalManagementPassword`, `Build`). Defaults live in `Build`: token/API-key providers, watcher, access manager, plugin host, core auth manager, model aliases, executors. Lifecycle in `sdk/shinway/service_lifecycle.go` (`Run`, `Shutdown`): load auth store, register auths/executors, start server, watcher, auto-refresh loops, usage, shutdown.
- **HTTP server** — `internal/api/server.go` (`NewServer`, `Start`), Gin. Fixed middleware order (do not reorder casually): `MaxBytesReader` (64 MiB) → Gin logger → recovery → trace ID → extra middleware → request logging → CORS → home heartbeat → route groups with `AuthMiddleware(s.accessManager)`. One TCP listener multiplexes HTTP and a RESP subset for the Redis queue (`internal/api/mux_listener.go`, `redis_queue_protocol.go`).
- **Routes** — `internal/api/server_routes.go` (`setupRoutes`): `/v1` (chat/completions, images, videos, Claude `/messages`, `/messages/count_tokens`, Responses + websocket, `/alpha/search`, `/live`, `/realtime`), `/openai/v1`, `/backend-api/codex`, `/v1beta` (Gemini), `/healthz`, `/management.html`, OAuth callbacks. Management under `/v0/management` and `/v0/resource/plugins` (`server_management.go`). One listener only — do not add a second public port.
- **Access auth** — `internal/api/server_middleware.go` (`AuthMiddleware`) → `sdk/access.Manager.Authenticate` (`sdk/access/manager.go`, `registry.go`). Fails closed (401) when no access provider is registered; sets `userApiKey`/`accessProvider`/`accessMetadata` in Gin context.
- **Handler orchestration** — `sdk/api/handlers/handlers.go` (`BaseAPIHandler`), `handlers_execution.go` (`executeWithAuthManagerFormats`), `handlers_stream.go` (`executeStreamWithAuthManagerFormats`). Applies plugin model router, resolves providers, builds `coreexecutor.Request`/`Options`, runs before/after-auth interceptors, calls `AuthManager.Execute`/`ExecuteStream`, applies response interceptors. Protocol-specific handlers in `sdk/api/handlers/{openai,claude,gemini}`.
- **Credential selection** — `sdk/shinway/auth/` (`conductor.go` `Manager`, `conductor_execution.go` `Execute`/`ExecuteStream`, `selector.go` round-robin/weighted/fill-first, `scheduler.go`, cooldown/session/status/persistence helpers). Multi-provider round-robin start, retries, cooldown waits, session enrichment, Home dispatch, Home concurrency. Executors are registered per provider in `sdk/shinway/service_executors.go`.
- **Executors** — `internal/runtime/executor/`; one implementation per provider (`claude_executor*.go`, `codex_executor*.go`, `gemini_executor*.go`, `antigravity_executor*.go`, `xai_executor*.go`, `openai_compat_executor.go`, Kimi/NVIDIA/DeepAI/FreePi/Zen/TokenRouter/OrcaRouter). Shared helpers in `internal/runtime/executor/helps/`. Contract: `sdk/shinway/executor/types.go` (`Request`, `Options`, `Response`, `StreamResult{Headers, Chunks}`).
- **Translators** — `sdk/translator/registry.go` (global `Registry`: `Register`, `TranslateRequest`, `TranslateStream`, `TranslateNonStream`, plugin hooks; `sync.RWMutex`); formats in `sdk/translator/formats.go`. Pairs live in `internal/translator/<target>/<source>/` and call `translator.Register(from, to, request, response)` in `init()`. `internal/translator/init.go` blank-imports every pair. **Direction inversion:** `TranslateRequest` looks up `requests[from][to]`, while `TranslateStream`/`TranslateNonStream` look up `responses[to][from]` — register both directions correctly.
- **Plugins** — `internal/pluginhost/host.go` (`Host`, `ApplyConfig`, `Snapshot`, `UnloadPlugin`), adapters into global registries, `sdk/pluginabi` + `sdk/pluginapi/types.go` (schema contract), `internal/pluginstore`. Native shared libraries: `<id>-v<semver>.(so|dylib|dll)` discovered in `plugins/<GOOS>/<GOARCH>/` then `plugins/`. Requires CGO; plugins are trusted in-process code (no sandbox). `pluginabi.SchemaVersion` is `2`.
- **Config** — `internal/config/` (`config.go`, `sdk_config.go`, `config_load.go`, `parse.go`, `config_normalization.go`, `config_validation.go`, `config_yaml.go`). YAML is the source of truth and is **not** env-expanded. Only store/Home/management values read env directly (`PGSTORE_*`, `GITSTORE_*`, `OBJECTSTORE_*`, `HOME_JWT`, `DEPLOY`, `MANAGEMENT_PASSWORD`; also `WRITABLE_PATH`, `MANAGEMENT_LOCAL_WEB_PATH`, `MANAGEMENT_STATIC_PATH`, `SHINWAY_WARP_*`). Config backend precedence: Home JWT → Postgres (`PGSTORE_DSN`) → object store (`OBJECTSTORE_ENDPOINT`) → Git (`GITSTORE_GIT_URL`) → `-config` path → `<cwd>/config.yaml`. `DEPLOY=cloud` enables cloud standby when config is missing.
- **Watcher / persistence** — `internal/watcher` (debounced config reload, auth update dispatch); `internal/usagestore` (SQLite via `modernc.org/sqlite` with `PRAGMA user_version`, JSONL writer, Postgres mirror); `internal/store` (`PostgresStore.EnsureSchema` idempotent inline schema, `GitTokenStore`, `ObjectTokenStore`). No migration framework — schema changes must be additive.
- **Other packages** — `internal/registry` (global model registry + embedded `models/models.json`), `internal/thinking`, `internal/signature`, `internal/cache`, `internal/redisqueue`, `internal/wsrelay`, `internal/client/codex/live` (WebRTC media), `internal/home`, `internal/homeplugins`, `internal/tui`, `internal/managementasset`, `internal/logging`, `internal/api/handlers/management`.
- **Modes change semantics** — Home mode (`HOME_JWT`): config/models/plugins sourced from Home, management API and control panel disabled (404), data-plane requests 503 when the heartbeat is down. `-tui` starts the TUI; `-tui -standalone` keeps local management.
- **SDK** — `sdk/*` is mostly type aliases (`type X = internal...`) or thin wrappers. Change behavior in `internal/`, update the alias/wrapper; never fork a parallel type.

## Key Directories

| Path | Purpose |
|---|---|
| `cmd/server/` | Main binary: flags, config backend selection, startup, modes (`-config`, `-tui`, `-standalone`, `-home-jwt`, OAuth login flags) |
| `cmd/fetch_*`, `cmd/validate_codex_models/` | Credentialed model-catalog utilities (separate mains) |
| `internal/api/` | Gin engine, middleware, routes, management API, HTTP/Redis multiplexer |
| `internal/api/handlers/management/` | Management API handlers: config/auth CRUD, OAuth, plugins, logs, usage, quota, WARP |
| `internal/auth/` | OAuth/login flows per provider |
| `internal/translator/` | Protocol translation pairs (**PR-guarded**, see guardrails) |
| `internal/runtime/executor/` | Native upstream executors per provider (+ `helps/` shared helpers) |
| `internal/thinking/`, `internal/signature/` | Thinking suffixes/appliers; signature validation/cloaking/replay |
| `internal/registry/` | Global model registry + embedded JSON catalogs |
| `internal/pluginhost/`, `internal/pluginstore/` | Plugin loading/hot-reload, adapters; plugin install/store |
| `internal/config/` | Config types, load/parse/normalize/validate, comment-preserving YAML save |
| `internal/store/`, `internal/usagestore/` | Postgres/Git/Object config+token stores; SQLite/JSONL/Postgres usage |
| `internal/watcher/`, `internal/cache/`, `internal/redisqueue/` | Hot reload, replay caches, usage queues |
| `internal/home/`, `internal/homeplugins/` | Home control-plane client and plugin sync |
| `internal/tui/` | Bubble Tea terminal UI (`-tui`) |
| `internal/wsrelay/`, `internal/client/codex/live/` | Gemini websocket relay, Codex live media/WebRTC |
| `sdk/` | Public embedding surface: builder, handlers, auth, translator, access, plugin API |
| `web/` | React management panel (Vite single-file build); state in Zustand stores; tests in `web/tests/` |
| `test/` | Root black-box Go package for cross-protocol E2E tests |
| `examples/plugin/` | Plugin examples in Go, C, Rust (separate Go modules); `examples/custom-provider`, `examples/http-request`, `examples/translator` SDK demos |
| `deploy/` | Docker entrypoints, WARP sidecar, Railway configs |
| `pgstore/`, `db/` | **Runtime data only** — config/auth spool and SQLite files; no Go code |
| `docs/` | SDK guides (English + Chinese), gitignored/local-only |

## Development Commands

Server (run from repo root):

| Purpose | Command |
|---|---|
| Build | `go build -o shinway ./cmd/server` |
| Versioned build | `CGO_ENABLED=1 go build -trimpath -ldflags "-s -w -X main.Version=$VERSION -X main.Commit=$COMMIT -X main.BuildDate=$BUILD_DATE" -o shinway ./cmd/server` |
| Portable (no plugins) | `CGO_ENABLED=0 go build -o shinway ./cmd/server` |
| Run | `./shinway -config config.yaml` |
| Run with TUI | `./shinway -tui -standalone -config config.yaml` |
| All Go tests | `go test ./...` |
| Targeted tests | `go test ./test ./internal/api ./internal/pluginhost` |
| Single test / pattern | `go test ./internal/runtime/executor -run 'TestClaudeExecutor\|TestCodexExecutor'` |
| Benchmarks | `go test ./internal/translator -bench . -benchmem` |
| Refresh model catalogs | `bash .github/scripts/refresh-model-catalogs.sh` |
| Validate Codex catalog | `go run ./cmd/validate_codex_models` |

Web (from `web/`):

| Purpose | Command |
|---|---|
| Install | `bun install --frozen-lockfile` |
| Dev server | `bun run dev` |
| Build (single-file `web/dist/index.html`) | `bun run build` |
| Tests | `bun test` (single file: `bun test tests/kimiProvider.test.ts`) |
| Lint | `bun run lint` |
| Type-check | `bun run type-check` |
| Format | `bun run format` |
| Full local gate | `bun run verify` (test + lint + build) |

Plugins / Docker:

| Purpose | Command |
|---|---|
| Build plugin examples | `make -C examples/plugin build` (artifacts in `examples/plugin/bin/`) |
| Example module tests | `(cd examples/plugin/request-lifecycle/go && go test ./...)` |
| Docker image | `docker build -t shinway .` |
| Compose | `docker compose up -d --build` (add `-f docker-compose.warp.yml` for WARP sidecar) |

Notes:

- `.env` is loaded from the **current working directory**. `config.yaml`, `db/` (`usage.db`), `logs/`, and `plugins/` are also cwd-relative; the default `auth-dir` is `~/.cli-proxy-api` (expanded from `~`). Run the binary from the repo root.
- No root `Makefile`; the only Makefile is `examples/plugin/Makefile`.
- `examples/plugin/*/*` Go modules are separate modules (`replace ../../../..`); root `go test ./...` does not cover them.
- CI (`pr-test-build.yml`) runs only `go build ./cmd/server` (after refreshing catalogs) — it does not run tests, vet, or lint. Run affected tests yourself.

## Code Conventions & Common Patterns

- **Packages by concern**: one package per concern under `internal/`; split files by sub-feature (`server_routes.go`, `config_lists.go`, `auth_files_crud.go`, `codex_executor_execute.go`). Tests are colocated `*_test.go`.
- **Naming**: short lowercase package names; import aliases like `coreauth`, `sdkaccess`, `sdktranslator`, `coreexecutor`, `sdkAuth`. Exported types/funcs have doc comments.
- **Global registries are intentional**: translator default registry, access providers, token store, model registry, thinking providers, usage plugins, redisqueue. Wiring order matters; tests can leak state. Prefer small constructors, but do not "fix" registries into DI without explicit scope.
- **Registration via blank imports**: new translator pairs need an entry in `internal/translator/init.go`; tests exercising translation must import `_ "internal/translator"` (and provider thinking appliers) or translation silently returns input. Token stores register through `RegisterTokenStore`.
- **Builder / options DI**: `sdk/shinway.Builder` fluent `With*` methods over sensible defaults in `Build`; server options in `internal/api/server_options.go` (`WithPluginHost`, `WithPostAuthHook`, `WithConfigReloadHook`, `WithLocalManagementPassword`, …). Plugin snapshots are immutable via `atomic.Value`.
- **Errors**: wrap with context — `fmt.Errorf("...: %w", err)`. Use coded/sentinel errors for HTTP mapping (`shinwayexecutor.RequestTerminatedError`, `sdkaccess.AuthError.HTTPStatusCode`, model cooldown errors with status/headers). API error body built by `BuildErrorResponseBody` (OpenAI shape). Fail closed on auth with no access provider.
- **Concurrency / async**: pass `c.Request.Context()` down; streaming uses channels (`*coreexecutor.StreamResult{Headers, Chunks}`, `<-chan []byte` + `<-chan *interfaces.ErrorMessage`). Guard mutable state with `sync.RWMutex`/`atomic` (`cfgMu`, `configUpdateMu`, registration mutexes); watcher debounce; background loops shut down via `Service.Shutdown`/`shutdownOnce`.
- **Config handling**: YAML source of truth, not env-expanded; normalize/validate after parse; deep-copy runtime config (`CloneForRuntime`); comment-preserving saves (`SaveConfigPreserveComments`); change detection via marshaled YAML snapshot. Additive persistence only (`PRAGMA user_version`, idempotent `EnsureSchema`).
- **Translator conventions**: directory `<target>/<source>`; both directions registered; request map `requests[from][to]`, response map `responses[to][from]`; blank-import in entry points/tests. Helper functions in `sdk/translator/helpers.go`, `internal/translator/common/`.
- **Management API**: disabled unless a management key/password is configured; disabled entirely in Home mode; plugin routes under `/v0/management/...` via `engine.NoRoute`.
- **Formatting**: Go is plain `gofmt` (no golangci-lint/vet gate). Web uses Prettier (`singleQuote`, `semi`, `printWidth: 100`) and ESLint flat config (`web/eslint.config.js`).
- **Web patterns**: React components under `web/src`, Zustand stores, axios client `web/src/services/api/client.ts` (Bearer management key), i18n JSON in `web/src/i18n/locales/` (en, zh-CN, zh-TW, ru), SCSS with auto-injected `@/styles/variables.scss`, `@` alias → `web/src`, tests in `web/tests/`.
- **Contribution guardrails** (enforced by workflows):
  - Do not include `AGENTS.md` in a PR (`agents-md-guard.yml` auto-closes any PR that adds/modifies/renames `AGENTS.md`).
  - Do not modify `internal/translator/**` in a PR (`pr-path-guard.yml`).
  - Target `dev`, not `main` (auto-retargeted).
  - Conventional commit prefixes (`fix:`, `feat:`, `docs:`, `test:`); release changelog filters out `docs:`/`test:`.
  - Do not hand-edit `internal/registry/models/models.json`; refresh from `github.com/shinmentakezo07/models`.
  - Do not run `examples/plugin/scripts/generate_examples.py` to fix examples (rewrites many files; emits stale `schema_version: 1`). Hand-edit examples and use `pluginabi.SchemaVersion` (2).

## Important Files

| File | Why it matters |
|---|---|
| `cmd/server/main.go` | Startup order, flags, `.env`, config backend selection, service/TUI launch |
| `internal/config/config_load.go`, `config_yaml.go` | YAML load/default/normalize/validate; comment-preserving save |
| `internal/api/server.go` | Gin engine, fixed middleware order, shared listener |
| `internal/api/server_routes.go` | Public route registration and panel serving |
| `internal/api/server_management.go` | Management routes + plugin dispatch |
| `sdk/api/handlers/handlers_execution.go` | Central non-stream execution orchestration + plugin interceptors |
| `sdk/api/handlers/handlers_stream.go` | Central streaming orchestration |
| `sdk/shinway/builder.go` | Default dependency wiring; `NewBuilder().WithConfig(...).Build()` |
| `sdk/shinway/service_lifecycle.go` | Auth loading, server start, watchers, background loops, shutdown |
| `sdk/shinway/service_executors.go` | Executor registration per provider |
| `sdk/shinway/auth/conductor_execution.go` | Credential selection, retries, cooldown, executor invocation |
| `sdk/translator/registry.go` | `Register`, `TranslateRequest`, `TranslateStream`, plugin hooks |
| `internal/pluginhost/host.go` | `ApplyConfig`, plugin scan/load/hot-reload |
| `sdk/pluginapi/types.go` | Host capability schema — plugin extension-point contract |
| `internal/managementasset/updater.go` | Panel asset resolution and runtime Bun rebuild |
| `config.example.yaml` | Authoritative, commented option reference |
| `.env.example`, `.env.cluster.example` | Store/management/Home env templates |
| `web/package.json`, `web/vite.config.ts` | Bun scripts, single-file build, `@` alias |
| `Dockerfile`, `deploy/allinone/entrypoint.sh` | Multi-stage CGO/bun build; container startup |
| `implment.md` | Implementation/port plan and non-negotiable preservation rules (not a user guide) |

## Runtime/Tooling Preferences

- **Go 1.26** (`go 1.26.0` in `go.mod`; release pins 1.26.4). `CGO_ENABLED=1` required for `.so`/`.dylib`/`.dll` plugins. SQLite is CGO-free (`modernc.org/sqlite`), so `CGO_ENABLED=0` still has a database but cannot load plugins. Release no-plugin builds assert no dynamic interpreter on Linux.
- **Bun is canonical for the web app** (`packageManager: bun@1.3.14`, committed `web/bun.lock`, Docker `oven/bun:1.3.14`). `web/package-lock.json` exists but is unused — do not run `npm ci`/`npm install`.
- **Web stack**: React 19.2, Vite 8.1 (`vite-plugin-singlefile`), TypeScript 6.0, ESLint 10, Prettier 3.9, Sass. `web/dist/index.html` is the whole panel — no external assets. `tsconfig.json` includes only `src` (tests excluded from `tsc` build).
- **Panel asset resolution** (`internal/managementasset/updater.go`): a local web checkout takes priority — `MANAGEMENT_LOCAL_WEB_PATH` (existing dir) → `<cwd>/web` → `<exe-dir>/web` — serving `web/dist/index.html` (rebuilt with `bun` at runtime when sources are fresher and `bun` is in PATH). Otherwise `MANAGEMENT_STATIC_PATH` (file or dir) → `WRITABLE_PATH/static` or `<config-dir>/static`, then GitHub release download (fallback URL).
- **Vite config**: alias `@` → `web/src`; SCSS auto-injects `@use "@/styles/variables.scss" as *;`; CSS modules camelCase; build target es2020; single-file output (`cssCodeSplit:false`).
- **Postgres/Git/Object stores** are optional and selected by env; precedence Home > Postgres > object store > Git. `pgstore/` is just the local spool directory.
- **Docker**: multi-stage — `golang:1.26-bookworm` (CGO build), `oven/bun:1.3.14` (panel build), `alpine:3.22` (WARP binaries), final `debian:bookworm` with `/shinway/shinway`, `/shinway/static/management.html`, `ENTRYPOINT ["/entrypoint.sh"]`, `TZ=Asia/Shanghai`, exposes `8317 8085 1455 54545 51121 11451`.
- **Plugin discovery**: `plugins/<GOOS>/<GOARCH>` then `plugins/`; `plugins.enabled` defaults false. Filenames are `<id>.<ext>` or `<id>-v<version>.<ext>`. Go plugins build with `go build -buildmode=c-shared`. ABI entry: `shinway_plugin_init`; JSON envelopes `{"ok":true,"result":...}` / `{"ok":false,"error":{...}}`; `ABIVersion=1`, `SchemaVersion=2`.
- **Config paths default to cwd-relative** (`config.yaml`, `db/`, `logs/`, `plugins/`); run the binary from the repo root. `auth-dir` defaults to `~/.cli-proxy-api` and supports `~`.
- `.github/scripts/refresh-model-catalogs.sh` honors `MODELS_REPOSITORY_URL`, `MODELS_REPOSITORY_REF`, `MODEL_CATALOG_DIR`.

## Testing & QA

- **Go**: standard library `testing` only (no testify/sqlmock/gomock/testcontainers). Colocated `*_test.go` under `internal/`, `sdk/`, `cmd/`; `test/` is one black-box package (`package test`) for cross-protocol E2E matrices (thinking, builtin tools, Claude Code sentinels, usage logging). `t.Parallel()` only where safe; globals leak between tests, so restore registry state with `t.Cleanup`.
- **Test style**: table-driven (`tests := []struct{...}` + `t.Run`), `httptest.NewRecorder()`/`NewRequest()` with `gin.CreateTestContext` (`gin.SetMode(gin.TestMode)` in management `TestMain`), `httptest.NewServer` fake upstreams, real loopback `net.Listen("tcp", "127.0.0.1:0")` where protocol matters, hand-written fakes, `t.TempDir()`, `t.Setenv()`, `t.Cleanup()`, fixtures in `testdata/`.
- **Hermetic**: no real providers, DB, Redis, Docker, network, or credentials. Loopback `httptest`/listeners only. Do not depend on `.env` or `config.yaml`; build config inline or in temp YAML.
- **Web**: `bun:test` only (`describe`/`test`/`expect`/`beforeEach`/`afterEach`), 37 files in `web/tests/*.test.ts`. Pure unit tests of helpers/stores (drive Zustand via `store.getState()`/`setState()`). Stub API singleton methods (`apiCallApi.request = ...`) and restore in `afterEach`; avoid `mock.module` (leaks across files in Bun). No DOM/React rendering, no Playwright.
- **Run**: `go test ./...`; targeted `go test ./test ./internal/api ./internal/pluginhost`, `go test ./internal/runtime/executor ./sdk/...`; filter with `-run` (Go regex). Web: `bun test` / `bun run verify` from `web/`. Example plugin modules: run `go test ./...` in each example's `go/` dir.
- **Slow areas** (target with `-run`): `test/thinking_conversion_test.go`, `internal/api/server_test.go`, `internal/client/codex/live/media_test.go` (WebRTC), `internal/home/client_test.go`, `internal/pluginhost/*_test.go`, `test/usage_logging_test.go`.
- **Benchmarks** run only with `-bench` (`internal/translator/{request,response}_benchmark_test.go`, executor/scheduler benchmark tests).
- **Skips are silent and environment-dependent**: signature corpus tests skip unless local `.agents/` / `docs/native-prompt-capture/` corpora exist; `examples/plugin/claude-web-search-router/go/detect_test.go` skips unless `temp/1.json` exists; one chmod test skips on unsupported FS; two Windows-only files (`//go:build windows`). No `-short` mode.
- **No coverage thresholds or coverage tooling**; no coverage gate in CI.
- **CI**: `pr-test-build.yml` builds `./cmd/server` only (after catalog refresh); `release.yaml` builds platform archives on tags; `docker-image.yml` builds images on `v*` tags; path/policy guards: `pr-path-guard.yml`, `agents-md-guard.yml`, `auto-retarget-main-pr-to-dev.yml`. Green CI proves compilation only — run affected package tests locally.
- **Adding cross-protocol tests in `test/`**: include blank imports (`_ "internal/translator"`, thinking providers) to trigger `init()` registration.
