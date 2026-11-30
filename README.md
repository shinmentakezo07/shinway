<h1 align="center">shinway</h1>

<p align="center">
  <strong>One local endpoint for OpenAI, Claude, and Gemini APIs.</strong><br/>
  Bring your own OAuth accounts or API keys, then keep using the clients and coding tools you already have.
</p>

<p align="center">
  <a href="https://go.dev/"><img alt="Go 1.26" src="https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white"></a>
  <a href="LICENSE"><img alt="MIT License" src="https://img.shields.io/badge/license-MIT-blue.svg"></a>
  <a href="#http-api"><img alt="OpenAI, Claude, Gemini" src="https://img.shields.io/badge/API-OpenAI%20%7C%20Claude%20%7C%20Gemini-6f42c1"></a>
  <a href="#install-locally"><img alt="Linux, macOS, Windows" src="https://img.shields.io/badge/platform-Linux%20%7C%20macOS%20%7C%20Windows-lightgrey"></a>
</p>

<p align="center">
  <a href="#quick-start"><strong>Quick start</strong></a> ·
  <a href="#install-locally"><strong>Install</strong></a> ·
  <a href="#configure"><strong>Configure</strong></a> ·
  <a href="#use-it-locally"><strong>Use it</strong></a> ·
  <a href="#configuration"><strong>Configuration</strong></a> ·
  <a href="#further-docs"><strong>Docs</strong></a>
</p>

---

`shinway` is a self-hosted AI gateway. It exposes OpenAI-, Claude-, and Gemini-compatible HTTP APIs in front of CLI/OAuth accounts and API-key providers. The project was previously documented as "CLI Proxy API". It is written in Go, ships with a React management panel, and can be embedded as a Go SDK.

- Module: `github.com/shinmentakezo07/shinway/v7`
- Go version: `1.26.0`
- Default address: `http://127.0.0.1:8317`
- License: MIT

## Quick start

Build and run from source:

```bash
git clone https://github.com/shinmentakezo07/shinway.git
cd shinway

cp config.example.yaml config.yaml
# Edit config.yaml: set api-keys and remote-management.secret-key.

go build -o shinway ./cmd/server
./shinway -config config.yaml
```

Open the management panel at [http://127.0.0.1:8317/management.html](http://127.0.0.1:8317/management.html) and sign in with your management key.

> **Before exposing it:** replace the template `api-keys`, set a strong `remote-management.secret-key`, and keep `host: "127.0.0.1"` unless you deliberately want LAN or internet access. See [Security notes](#security-notes).

<details>
<summary><strong>Table of contents</strong></summary>

- [Quick start](#quick-start)
- [Install locally](#install-locally)
- [Configure](#configure)
- [Use it locally](#use-it-locally)
- [Highlights](#highlights)
- [Architecture](#architecture)
- [Supported upstreams](#supported-upstreams)
- [HTTP API](#http-api)
- [Authentication](#authentication)
- [Configuration](#configuration)
- [Management API and web panel](#management-api-and-web-panel)
- [Usage analytics](#usage-analytics)
- [Plugins](#plugins)
- [Terminal UI](#terminal-ui)
- [Go SDK](#go-sdk)
- [Storage backends](#storage-backends)
- [Home mode](#home-mode)
- [Files and directories](#files-and-directories)
- [Security notes](#security-notes)
- [Troubleshooting](#troubleshooting)
- [Development](#development)
- [Project layout](#project-layout)
- [Further docs](#further-docs)
- [License](#license)

</details>

## Install locally

### Requirements

| Requirement | Needed for |
| --- | --- |
| Go `1.26+` | Building the server from source |
| Bun `1.3.14` | Rebuilding the management panel from `web/` (optional) |
| C toolchain + CGO | Building or loading C-ABI plugins (optional) |
| A writable directory | `config.yaml`, `auth-dir`, `logs/`, and `db/` |

The binary is self-contained apart from optional plugin shared libraries. The usage database uses CGO-free SQLite.

### Option 1: Download a release build

Download the archive for your OS and architecture from the [releases page](https://github.com/shinmentakezo07/shinway/releases), then extract it:

```bash
tar -xzf shinway_*_linux_amd64.tar.gz
cd shinway_*_linux_amd64
```

Release archives currently ship the server as `cli-proxy-api` (the former project name). Rename it for convenience:

```bash
mv cli-proxy-api shinway
chmod +x shinway
```

On macOS, use the `darwin` archive for your CPU (`amd64` or `aarch64`). On Windows, extract the `.zip` and run `cli-proxy-api.exe`, or rename it to `shinway.exe`.

### Option 2: Build from source

Install Go 1.26 or newer, then clone the repository:

```bash
git clone https://github.com/shinmentakezo07/shinway.git
cd shinway
```

Build a release-style binary with version metadata:

```bash
VERSION="$(git describe --tags --always --dirty 2>/dev/null || echo dev)"
COMMIT="$(git rev-parse --short HEAD 2>/dev/null || echo none)"
BUILD_DATE="$(date -u +%Y-%m-%dT%H:%M:%SZ)"

CGO_ENABLED=1 go build -trimpath \
  -ldflags "-s -w -X main.Version=${VERSION} -X main.Commit=${COMMIT} -X main.BuildDate=${BUILD_DATE}" \
  -o shinway ./cmd/server
```

On Windows PowerShell:

```powershell
go build -trimpath -ldflags "-s -w" -o shinway.exe ./cmd/server
.\shinway.exe -config config.yaml
```

Install it on your `PATH` (Linux/macOS):

```bash
sudo install -m 0755 shinway /usr/local/bin/shinway
shinway --help
```

For a portable binary without plugin support, build with `CGO_ENABLED=0`. Build with `CGO_ENABLED=1` when you want to load C-ABI plugins.

Cross-compilation examples:

| Target | Command |
| --- | --- |
| Linux x86_64 | `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o shinway ./cmd/server` |
| Linux arm64 | `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o shinway ./cmd/server` |
| macOS Intel | `CGO_ENABLED=1 GOOS=darwin GOARCH=amd64 go build -o shinway ./cmd/server` |
| macOS Apple Silicon | `CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 go build -o shinway ./cmd/server` |
| Windows x86_64 | `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o shinway.exe ./cmd/server` |

Cross-compiling with CGO requires a matching C toolchain. Use `CGO_ENABLED=0` for the simplest portable builds.

### Option 3: Run with Docker

```bash
docker build -t shinway .

docker run -d --name shinway \
  -p 8317:8317 \
  -e MANAGEMENT_PASSWORD=change-me \
  -v "$PWD/config.yaml:/shinway/config.yaml" \
  -v "$PWD/auths:/root/.cli-proxy-api" \
  -v "$PWD/logs:/shinway/logs" \
  -v "$PWD/db:/shinway/db" \
  shinway
```

Or with Compose:

```bash
docker compose up -d --build
```

When running in Docker, set `host: "0.0.0.0"` in `config.yaml` so the published port can reach the server inside the container. The Dockerfile builds the Go server and compiles the React panel into a single `management.html`.

### Verify the installation

```bash
shinway --help
curl -fsS http://127.0.0.1:8317/healthz
```

Expected health response:

```json
{"status":"ok"}
```

## Configure

### Minimal config

Create `config.yaml` next to the binary, or pass an explicit path with `-config`. A safe local starting point:

```yaml
host: "127.0.0.1"          # local-only access
port: 8317

auth-dir: "~/.cli-proxy-api"

api-keys:
  - "sk-local-change-me"

remote-management:
  allow-remote: false      # keep the panel local-only
  secret-key: "change-this-management-key"
```

`config.example.yaml` is the fully commented reference covering every provider, retry, routing, plugin, log, and storage option.

### First-run checklist

1. Replace the template `api-keys`. If any key is still `your-api-key-1`, `your-api-key-2`, or `your-api-key-3`, the server enables example-key safe mode and disables proxy endpoints until those values are changed.
2. Set `remote-management.secret-key` or the `MANAGEMENT_PASSWORD` environment variable to enable `/v0/management` and the panel.
3. Add at least one provider credential, either with a login command or through the management panel.
4. Keep `host` at `127.0.0.1` until you have read the [Security notes](#security-notes).
5. Start the server and confirm `/healthz` responds.

### Add credentials

OAuth/file-backed providers can be added from the terminal:

```bash
shinway -config config.yaml -codex-login
shinway -config config.yaml -codex-device-login
shinway -config config.yaml -claude-login
shinway -config config.yaml -antigravity-login
shinway -config config.yaml -kimi-login
shinway -config config.yaml -xai-login
```

Add `-no-browser` on a headless machine. Credentials are saved under `auth-dir`, which defaults to `~/.cli-proxy-api`.

API-key providers are configured in YAML sections such as `gemini-api-key`, `claude-api-key`, `codex-api-key`, `xai-api-key`, `nvidia-api-key`, `zen-api-key`, `tokenrouter-api-key`, `orcarouter-api-key`, `openai-compatibility`, and `vertex-api-key`. You can also add and edit them in the panel.

### Run it as a service (Linux)

```ini
# /etc/systemd/system/shinway.service
[Unit]
Description=shinway AI gateway
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
WorkingDirectory=/home/yourname/shinway
ExecStart=/usr/local/bin/shinway -config /home/yourname/shinway/config.yaml
Restart=on-failure
RestartSec=3
# Environment=MANAGEMENT_PASSWORD=change-me

[Install]
WantedBy=multi-user.target
```

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now shinway
sudo systemctl status shinway
```

## Use it locally

All examples assume the server is running on `http://127.0.0.1:8317` with the proxy key `sk-local-change-me`. Replace the model name with one returned by `/v1/models`.

### Check the model list

```bash
curl -s http://127.0.0.1:8317/v1/models \
  -H "Authorization: Bearer sk-local-change-me"
```

### OpenAI-compatible clients

```bash
curl -s http://127.0.0.1:8317/v1/chat/completions \
  -H "Authorization: Bearer sk-local-change-me" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "gpt-5",
    "messages": [{"role": "user", "content": "Hello"}]
  }'
```

Python:

```python
from openai import OpenAI

client = OpenAI(
    base_url="http://127.0.0.1:8317/v1",
    api_key="sk-local-change-me",
)

response = client.chat.completions.create(
    model="gpt-5",
    messages=[{"role": "user", "content": "Hello"}],
)
print(response.choices[0].message.content)
```

Node.js:

```js
import OpenAI from "openai";

const client = new OpenAI({
  baseURL: "http://127.0.0.1:8317/v1",
  apiKey: "sk-local-change-me",
});

const response = await client.chat.completions.create({
  model: "gpt-5",
  messages: [{ role: "user", content: "Hello" }],
});
console.log(response.choices[0].message.content);
```

### Anthropic-compatible clients

```bash
curl -s http://127.0.0.1:8317/v1/messages \
  -H "x-api-key: sk-local-change-me" \
  -H "anthropic-version: 2023-06-01" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "claude-sonnet-4-5",
    "max_tokens": 256,
    "messages": [{"role": "user", "content": "Hello"}]
  }'
```

Python:

```python
from anthropic import Anthropic

client = Anthropic(
    base_url="http://127.0.0.1:8317",
    api_key="sk-local-change-me",
)

message = client.messages.create(
    model="claude-sonnet-4-5",
    max_tokens=256,
    messages=[{"role": "user", "content": "Hello"}],
)
print(message.content)
```

### Claude Code

```bash
export ANTHROPIC_BASE_URL="http://127.0.0.1:8317"
export ANTHROPIC_AUTH_TOKEN="sk-local-change-me"
claude
```

### Codex CLI

A typical `~/.codex/config.toml` provider entry:

```toml
model_provider = "shinway"
model = "gpt-5"

[model_providers.shinway]
name = "shinway"
base_url = "http://127.0.0.1:8317/v1"
env_key = "SHINWAY_API_KEY"
wire_api = "responses"
```

```bash
export SHINWAY_API_KEY="sk-local-change-me"
codex
```

### Gemini-compatible clients

```bash
curl -s "http://127.0.0.1:8317/v1beta/models/<gemini-model>:generateContent?key=sk-local-change-me" \
  -H "Content-Type: application/json" \
  -d '{
    "contents": [{"role": "user", "parts": [{"text": "Hello"}]}]
  }'
```

The proxy accepts client credentials through `Authorization: Bearer`, `x-api-key`, `x-goog-api-key`, `?key=`, or `?auth_token=`.

## Highlights

- Protocol translation between OpenAI Chat Completions/Responses, Anthropic Messages, Gemini `generateContent`/Interactions, Codex, and Antigravity request shapes.
- OAuth login flows for Codex, Claude, Antigravity (Gemini), Kimi, xAI, FreePi, and DeepAI, with credentials persisted as JSON files in `auth-dir`.
- API-key providers for Gemini, Claude, Codex, xAI, NVIDIA NIM, OpenCode Zen, TokenRouter, OrcaRouter, Vertex AI, and generic OpenAI-compatible endpoints.
- Multiple credentials per provider with `round-robin`, `weighted-round-robin`, and `fill-first` routing, optional session affinity, cooldowns, and retry-on-failure.
- Streaming (SSE) and WebSocket transports where the upstream supports them, including Codex Responses WebSocket and Codex Live/Realtime relay.
- Model aliasing, prefixing, excluded models, per-credential headers, per-credential proxies, and payload default/override/filter rules.
- Persistent usage analytics in SQLite (`db/usage.db`), a JSON Lines mirror, and an optional PostgreSQL mirror.
- Management API under `/v0/management` plus a single-file React control panel at `/management.html`.
- Dynamic plugin host for in-process shared libraries (C ABI), including custom executors, translators, auth providers, schedulers, and management routes.
- Optional Postgres-, Git-, or S3-compatible-backed token/config storage instead of local files.
- Embeddable Go SDK (`sdk/shinway`) with the same routing, auth, watcher, and translation layers used by the server.

## Architecture

```
 CLI / SDK clients
   │  OpenAI / Claude / Gemini / Codex protocols
   ▼
 ┌──────────────────────────────────────────────────────────────┐
 │ HTTP server (Gin)                                            │
 │  /v1, /v1beta, /openai/v1, /backend-api/codex, /healthz      │
 │  client API-key auth → request/response translation pipeline │
 └───────────────┬───────────────────────────┬──────────────────┘
                 │                           │
                 ▼                           ▼
        Credential router              Plugin host (C ABI)
        (round-robin / weighted /      executors, translators,
         fill-first / affinity)        auth, schedulers, routes
                 │
                 ▼
        Provider executors
        Codex · Claude · Antigravity · Gemini · Kimi · xAI
        NVIDIA NIM · Zen · TokenRouter · OrcaRouter
        OpenAI-compatible · Vertex AI · FreePi · DeepAI
                 │
                 ▼
        Upstream provider APIs

 Side channels:
   Management API + panel (/v0/management, /management.html)
   Usage store (SQLite + JSONL + optional PostgreSQL)
   Config/auth watchers for hot reload
```

Request flow:

1. A client calls an OpenAI/Claude/Gemini-shaped endpoint with a proxy API key.
2. The access manager validates the key; plugins may also participate in request authentication.
3. The translator layer normalizes the request to the target provider's protocol.
4. The credential router selects an available auth record or API key using the configured strategy, honoring cooldowns and model filters.
5. The provider executor performs the upstream call and streams or returns the response.
6. The response is translated back to the client's protocol, and usage is recorded.

## Supported upstreams

### OAuth / file-backed credentials

| Provider | Credential type | Login |
| --- | --- | --- |
| OpenAI Codex (GPT models) | OAuth JSON in `auth-dir` | `-codex-login`, `-codex-device-login`, or the management panel |
| Anthropic Claude Code | OAuth JSON in `auth-dir` | `-claude-login` or the management panel |
| Google Antigravity (Gemini models) | OAuth JSON in `auth-dir` | `-antigravity-login` or the management panel |
| Kimi | OAuth/token JSON in `auth-dir` | `-kimi-login` or the management panel |
| xAI Grok | OAuth JSON in `auth-dir` | `-xai-login` or the management panel |
| FreePi | Token JSON in `auth-dir` | Management panel OAuth flow |
| DeepAI | Token JSON in `auth-dir` | Management panel OAuth flow |

Authentication files can also be uploaded and inspected through the management API (`/v0/management/auth-files`).

### API-key and compatible providers

| Config section | Provider |
| --- | --- |
| `gemini-api-key` | Google Generative Language API |
| `interactions-api-key` | Gemini Interactions API credentials |
| `claude-api-key` | Anthropic-compatible Claude endpoints, including cloaking options |
| `codex-api-key` | OpenAI Codex/Responses API keys, including WebSocket and Alpha Search |
| `xai-api-key` | xAI Grok API |
| `nvidia-api-key` | NVIDIA NIM hosted models |
| `zen-api-key` | OpenCode Zen |
| `tokenrouter-api-key` | TokenRouter |
| `orcarouter-api-key` | OrcaRouter |
| `openai-compatibility` | Any OpenAI Chat Completions-compatible upstream |
| `vertex-api-key` | Vertex AI service-account/compatible credentials (also `-vertex-import`) |

Each provider entry supports priorities, weights, prefixes, model aliases, excluded models, custom headers, and a per-entry proxy URL. Generic OpenAI-compatible entries additionally support multiple API-key entries and model capability hints (`image`, input/output modalities, thinking configuration).

## HTTP API

All model routes require a proxy API key configured in `api-keys`. The health check, root information route, OAuth callbacks, and the management panel do not.

| Method | Path | Purpose |
| --- | --- | --- |
| GET/HEAD | `/healthz` | Health check |
| GET | `/` | Basic server information |
| GET | `/v1/models` | Unified model list |
| POST | `/v1/chat/completions` | OpenAI Chat Completions |
| POST | `/v1/completions` | OpenAI legacy completions |
| GET/POST | `/v1/responses` | OpenAI Responses (POST and WebSocket GET) |
| POST | `/v1/responses/compact` | Responses compaction |
| POST | `/v1/messages` | Anthropic Messages |
| POST | `/v1/messages/count_tokens` | Anthropic token counting |
| POST | `/v1/images/generations`, `/v1/images/edits` | Image generation and editing |
| POST | `/v1/videos`, `/v1/videos/generations`, `/v1/videos/edits`, `/v1/videos/extensions` | xAI video operations |
| GET | `/v1/videos/:request_id` | Video result retrieval |
| POST | `/v1/alpha/search` | Codex Alpha Search |
| POST | `/v1/live`, `/v1/realtime/calls` | Codex Live / Realtime session entry |
| GET | `/v1/live/:call_id`, `/v1/realtime/calls/:call_id`, `/v1/realtime` | Live sideband channels |
| POST | `/openai/v1/videos` | OpenAI-shaped video creation |
| GET | `/openai/v1/videos/:video_id`, `/openai/v1/videos/:video_id/content` | Video result and content |
| GET/POST | `/backend-api/codex/responses` | Codex CLI direct aliases |
| POST | `/backend-api/codex/responses/compact`, `/backend-api/codex/alpha/search` | Codex direct aliases |
| GET | `/v1beta/models` | Gemini model list |
| POST | `/v1beta/interactions` | Gemini Interactions |
| GET/POST | `/v1beta/models/*action` | Gemini `generateContent`, `streamGenerateContent`, etc. |
| GET | `/anthropic/callback`, `/codex/callback`, `/antigravity/callback` | OAuth redirect receivers |
| GET | `/management.html` | Bundled management control panel |

OAuth login commands may open provider-specific callback ports: Codex `1455`, Claude `54545`, and Antigravity `51121`. Use `-oauth-callback-port` to override the callback port where supported.

## Authentication

There are two independent keys:

- **Proxy API keys** (`api-keys`): presented by clients to `/v1`, `/v1beta`, etc.
- **Management key** (`remote-management.secret-key` or `MANAGEMENT_PASSWORD`): presented by the panel or management clients to `/v0/management`.

The management key is not an API key for model traffic. A plaintext management key in YAML is hashed on startup. Management routes return `404` when no secret is configured. Non-localhost management access also requires `remote-management.allow-remote: true`.

### Login commands

```bash
shinway -config config.yaml -codex-login
shinway -config config.yaml -codex-device-login
shinway -config config.yaml -claude-login
shinway -config config.yaml -antigravity-login
shinway -config config.yaml -kimi-login
shinway -config config.yaml -xai-login
shinway -config config.yaml -vertex-import /path/to/service-account.json
```

Add `-no-browser` on headless machines. OAuth credentials are written to `auth-dir`, which defaults to `~/.cli-proxy-api` and is configurable with `auth-dir`.

## Configuration

The server reads `config.yaml` from the working directory by default. Override it with `-config /path/to/config.yaml`. The main sections are:

| Section | Purpose |
| --- | --- |
| `host`, `port`, `tls` | Listener address and optional HTTPS certificate/key |
| `api-keys` | Client keys accepted by the proxy |
| `auth-dir` | Where OAuth/file credentials are stored |
| `remote-management` | Management key, remote access, panel behavior |
| `plugins` | Dynamic plugin loading, store sources, per-plugin config |
| `debug`, `pprof` | Debug logging and optional pprof server |
| `commercial-mode` | Disables high-overhead request logging/middleware |
| `logging-to-file`, `logs-max-total-size-mb`, `error-logs-max-files` | Log destination and rotation |
| `usage-statistics-enabled`, `redis-usage-queue-retention-seconds` | In-memory usage aggregation and queue retention |
| `proxy-url` | Global upstream proxy (`http`, `https`, `socks5`) |
| `request-retry`, `max-retry-credentials`, `max-retry-interval` | Retry behavior |
| `disable-cooling`, `save-cooldown-status`, `transient-error-cooldown-seconds` | Cooldown behavior |
| `quota-exceeded` | Project/model fallback after quota errors |
| `routing` | Credential strategy and session affinity |
| `gemini-api-key`, `claude-api-key`, `codex-api-key`, `xai-api-key`, `nvidia-api-key`, `zen-api-key`, `tokenrouter-api-key`, `orcarouter-api-key` | Provider API keys |
| `openai-compatibility`, `vertex-api-key`, `interactions-api-key` | Compatible and Vertex providers |
| `oauth-excluded-models`, `oauth-model-alias` | Model filtering and aliasing for OAuth credentials |
| `payload` | Default/override/filter rules applied to upstream JSON payloads |
| `codex`, `xai`, `nvidia` | Provider-wide behavior switches |
| `nonstream-keepalive-interval`, `streaming` | Keep-alives for long-running responses |

### Routing

```yaml
routing:
  strategy: "round-robin"        # round-robin | weighted-round-robin | fill-first
  session-affinity: false
  session-affinity-ttl: "1h"
```

- `round-robin` cycles through matching credentials.
- `weighted-round-robin` uses each credential's `weight` (default `1`, maximum `1,000,000`).
- `fill-first` keeps using the first available credential.
- `session-affinity` binds a session to a credential until it becomes unavailable or the TTL expires.

`priority` on provider entries controls preference before the strategy is applied.

### Retries and cooldowns

Failed requests can be retried across credentials. The default retry codes are `403`, `408`, `500`, `502`, `503`, and `504`. Cooldowns remove failing credentials from selection for a period, and `transient-error-cooldown-seconds` controls transient-error handling (`0` keeps the 60-second legacy default, `-1` disables transient cooldowns).

### Payload rules

`payload` applies gjson/sjson path rules to matching models:

- `default` / `default-raw`: set a value only when missing.
- `override` / `override-raw`: always set a value.
- `filter`: remove paths.

Rules can match model name patterns, translator protocol, source protocol, headers, and payload conditions. This is useful for injecting reasoning settings or stripping unsupported fields per provider.

## Management API and web panel

The management API is mounted under `/v0/management`. It is enabled when a management secret is configured, either in YAML or via `MANAGEMENT_PASSWORD`. Route families include:

| Area | Endpoints |
| --- | --- |
| Configuration | `GET/PUT /config`, `GET/PUT /config.yaml`, `/latest-version` |
| API keys | `/api-keys`, `/api-key-usage` |
| Provider credentials | `/gemini-api-key`, `/claude-api-key`, `/codex-api-key`, `/xai-api-key`, `/nvidia-api-key`, `/zen-api-key`, `/tokenrouter-api-key`, `/orcarouter-api-key`, `/openai-compatibility`, `/vertex-api-key`, `/interactions-api-key` |
| OAuth credentials | `/auth-files`, `/auth-files/models`, `/oauth-model-alias`, `/oauth-excluded-models`, provider `*-auth-url` endpoints |
| Usage | `/usage-stats`, `/usage-records`, `/usage-queue` |
| Logs | `/logs`, `/request-log`, `/request-error-logs` |
| Runtime settings | `/debug`, `/logging-to-file`, `/proxy-url`, `/routing/strategy`, `/request-retry`, `/ws-auth` |
| Plugins | `/plugins`, `/plugin-store`, `/plugins/:id/config` |
| OAuth callbacks | `/oauth-callback` |

Authentication:

```bash
curl http://127.0.0.1:8317/v0/management/config \
  -H "Authorization: Bearer YOUR_MANAGEMENT_KEY"
```

The web panel is served at `/management.html`. By default the server looks for a local `web/` source tree and builds it, falls back to `MANAGEMENT_STATIC_PATH`, then downloads a release asset from `remote-management.panel-github-repository`. The panel covers dashboard, providers, auth files, OAuth, quota, usage, plugins, config, logs, and system pages.

## Usage analytics

Every upstream request is recorded by the usage store, independently of `usage-statistics-enabled` (that flag controls only in-memory aggregation and the management usage queue). Data is written to:

- `db/usage.db`: SQLite database in WAL mode (CGO-free `modernc.org/sqlite`).
- `db/usage.jsonl`: JSON Lines mirror.
- Optional PostgreSQL `usage_records` table when `PGSTORE_DSN` is set.

Each record includes provider, model, alias, endpoint, proxy API key, auth file, input/output/reasoning/cache tokens, latency, TPS, and time to first byte. Retention is unlimited by default; purge old rows with:

```bash
curl -X DELETE "http://127.0.0.1:8317/v0/management/usage-records?before=<unix-ms>" \
  -H "Authorization: Bearer YOUR_MANAGEMENT_KEY"
```

The database location is based on the server's working directory, not `auth-dir`. Keep the working directory or mounted `db/` volume stable to preserve history.

## Plugins

The plugin host loads trusted in-process shared libraries that implement the C ABI and JSON method protocol. Go examples are built with:

```bash
go build -buildmode=c-shared -o plugin.so ./path/to/plugin
```

Enable plugins in `config.yaml`:

```yaml
plugins:
  enabled: true
  dir: "plugins"
  store-sources:
    - "https://example.com/shinway-plugins/registry.json"
  configs:
    my-plugin:
      enabled: true
      priority: 1
      # plugin-specific fields are preserved verbatim
```

Plugin capabilities include provider executors, input/output translators, request/response normalizers, thinking appliers, auth providers, frontend auth, model routers, schedulers, request interceptors and lifecycle hooks, usage observers, command-line flags, management API routes, resources, and host callbacks. Native built-in flags and routes take precedence over plugin-provided ones.

The built-in plugin store is always available; `store-sources` adds third-party registries, and `store-auth` configures registry/artifact authentication from environment variables. See `examples/plugin/` for Go, C, and Rust examples of each capability.

## Terminal UI

```bash
# Management client against an already-running server
shinway -config config.yaml -tui

# Embedded local server plus TUI in one process
shinway -config config.yaml -tui -standalone
```

The TUI provides dashboard, auth, config, keys, logs, and OAuth tabs. In standalone mode the server binds the configured port and generates an ephemeral management password for the TUI connection.

## Go SDK

The `sdk/shinway` package embeds the proxy as a library, reusing the same config, auth, watcher, translation, and executor layers.

```go
import (
    "context"

    "github.com/shinmentakezo07/shinway/v7/sdk/config"
    "github.com/shinmentakezo07/shinway/v7/sdk/shinway"
)

cfg, err := config.LoadConfig("config.yaml")
if err != nil {
    panic(err)
}

svc, err := shinway.NewBuilder().
    WithConfig(cfg).
    WithConfigPath("config.yaml").
    Build()
if err != nil {
    panic(err)
}

if err := svc.Run(context.Background()); err != nil {
    panic(err)
}
```

Server options allow custom middleware, routes, engine configuration, and request loggers. See [docs/sdk-usage.md](docs/sdk-usage.md), [docs/sdk-advanced.md](docs/sdk-advanced.md), [docs/sdk-access.md](docs/sdk-access.md), and [docs/sdk-watcher.md](docs/sdk-watcher.md).

## Storage backends

By default, config and credentials are local files. The following environment variables switch to a shared backend:

| Backend | Environment variables |
| --- | --- |
| PostgreSQL | `PGSTORE_DSN`, `PGSTORE_SCHEMA` (optional), `PGSTORE_LOCAL_PATH` (optional spool) |
| Git repository | `GITSTORE_GIT_URL`, `GITSTORE_GIT_USERNAME`, `GITSTORE_GIT_TOKEN`, `GITSTORE_GIT_BRANCH`, `GITSTORE_LOCAL_PATH` |
| S3-compatible object store | `OBJECTSTORE_ENDPOINT`, `OBJECTSTORE_ACCESS_KEY`, `OBJECTSTORE_SECRET_KEY`, `OBJECTSTORE_BUCKET`, `OBJECTSTORE_LOCAL_PATH` |

Postgres takes precedence over object storage, which takes precedence over Git. These backends persist `config.yaml`, auth files, and (for Postgres) the optional usage mirror. Local management panel and logs still use the working directory.

## Home mode

Home mode connects the edge server to a control plane instead of loading local config:

```bash
shinway -home-jwt "$HOME_JWT"
```

The JWT bootstraps mTLS credentials and fetches configuration and plugin state. In Home mode, local Postgres/Git/object stores and the local management API are disabled (`/v0/management` returns `404`). Use `-home-disable-cluster-discovery` to keep using the JWT's configured address instead of CLUSTER NODES discovery.

## Files and directories

| Path | Contents |
| --- | --- |
| `config.yaml` | Active configuration (override with `-config`) |
| `<auth-dir>/` | OAuth and token JSON files; default `~/.cli-proxy-api` |
| `db/usage.db`, `db/usage.jsonl` | Usage analytics and mirror |
| `logs/` | Application and request logs when file logging is enabled |
| `plugins/` | Dynamic plugin shared libraries |
| `static/management.html` | Built panel path in the Docker image |
| `web/` | React/TypeScript panel source; `web/dist/index.html` after a build |
| `pgstore/`, `gitstore/`, `objectstore/` | Local workspaces when the corresponding backend is enabled |

## Security notes

- Bind to `127.0.0.1` for local-only use. Set `host: "0.0.0.0"` only when you intend to expose the service.
- Use long, random values for both `api-keys` and `remote-management.secret-key`. They protect different surfaces.
- Keep `remote-management.allow-remote: false` unless you need remote panel access.
- Terminate TLS at the proxy or a reverse proxy before sending credentials over an untrusted network.
- Treat plugin shared libraries as trusted code. A plugin runs inside the server process.
- Auth files and `config.yaml` contain credentials. Restrict filesystem permissions and do not commit them.

## Troubleshooting

| Symptom | Likely cause and fix |
| --- | --- |
| `/v0/management` returns `404` | No management secret is configured. Set `remote-management.secret-key` or `MANAGEMENT_PASSWORD`. |
| Model requests return `401` | The client key does not match any entry in `api-keys`. |
| Model requests are disabled at startup | Template keys `your-api-key-1/2/3` are still configured. Replace them. |
| `no available auth` or empty model list | No provider credentials are loaded. Add an API key or run an OAuth login. |
| `address already in use` | Another process uses port `8317`. Change `port` or stop the other process. |
| Management panel is missing | Build `web/` or set `MANAGEMENT_STATIC_PATH` to a built `management.html`. |
| Usage history disappeared | The server ran from a different working directory. Mount or run from a stable `db/` directory. |
| Plugin fails to load | The binary was built with `CGO_ENABLED=0`, or the plugin targets a different OS/architecture. |

For request-level detail, enable `debug: true`, check the logs page in the panel, or read `logs/` when `logging-to-file` is enabled.

## Development

```bash
# Build the server
go build -o shinway ./cmd/server

# Run all Go tests
go test ./...

# Start with a specific config
./shinway -config config.yaml

# Management panel
cd web
bun install --frozen-lockfile
bun run dev      # Vite dev server
bun run verify   # tests + lint + type-check + production build
```

Useful flags:

| Flag | Purpose |
| --- | --- |
| `-config` | Configuration file path |
| `-password` | Local management password for embedded/TUI use |
| `-tui`, `-standalone` | Terminal UI modes |
| `-local-model` | Use embedded model catalogs and skip remote catalog updates |
| `-codex-login`, `-codex-device-login` | Codex OAuth flows |
| `-claude-login`, `-antigravity-login`, `-kimi-login`, `-xai-login` | Other OAuth flows |
| `-no-browser`, `-oauth-callback-port` | Headless and callback-port controls |
| `-vertex-import`, `-vertex-import-prefix` | Import Vertex service-account credentials |
| `-home-jwt`, `-home-disable-cluster-discovery` | Home/control-plane mode |

CI builds `./cmd/server`; the release workflow builds cross-platform binaries, and the Docker workflow publishes multi-architecture images.

## Project layout

| Path | Role |
| --- | --- |
| `cmd/server` | Main binary: flags, config loading, store selection, login commands, TUI/server startup |
| `cmd/fetch_*`, `cmd/validate_codex_models` | Model catalog maintenance tools |
| `internal/api` | Gin server, routing, middleware, protocol multiplexer, management routes |
| `internal/api/handlers/management` | Management API implementation |
| `internal/auth` | Provider OAuth/login implementations |
| `internal/client` | Provider-specific clients (Claude, Codex, Codex Live) |
| `internal/config` | Config types, parsing, validation, normalization, defaults |
| `internal/registry` | Model catalog registry and remote updaters |
| `internal/runtime/executor` | Provider executors and execution helpers |
| `internal/translator` | Protocol translation between OpenAI, Claude, Gemini, Codex, Antigravity, Interactions |
| `internal/pluginhost` | Dynamic plugin loading, ABI adapters, routing, management dispatch |
| `internal/usagestore` | SQLite usage store and JSONL/Postgres mirrors |
| `internal/home` | Home control-plane client and mTLS |
| `internal/tui` | Terminal management UI |
| `internal/store` | Postgres, Git, and object-store token backends |
| `sdk/shinway` | Embeddable service builder and lifecycle |
| `sdk/api`, `sdk/auth`, `sdk/access`, `sdk/translator`, `sdk/pluginapi` | Public SDK surfaces |
| `web/` | React + TypeScript management panel |
| `examples/` | SDK and plugin examples |
| `docs/` | SDK reference documentation |
| `test/` | Cross-cutting integration and translation tests |

## Further docs

- [SDK usage](docs/sdk-usage.md)
- [SDK advanced: executors and translators](docs/sdk-advanced.md)
- [SDK access providers](docs/sdk-access.md)
- [SDK watcher](docs/sdk-watcher.md)
- [Plugin examples](examples/plugin/README.md)
- [Example configuration](config.example.yaml)

## License

MIT. See [LICENSE](LICENSE).
