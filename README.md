<p align="center">
  <img src="assets/readme/hero.svg" alt="shinway - one endpoint for OpenAI, Claude, and Gemini APIs" width="100%" />
</p>

<p align="center">
  <strong>One local endpoint for OpenAI, Claude, and Gemini APIs.</strong><br/>
  Bring your own OAuth accounts or API keys. Keep the clients and coding tools you already use.
</p>

<p align="center">
  <a href="https://go.dev/"><img alt="Go 1.26" src="https://img.shields.io/badge/Go-1.26-00ADD8?style=flat-square&logo=go&logoColor=white"></a>
  <a href="LICENSE"><img alt="MIT License" src="https://img.shields.io/badge/license-MIT-7C5CFF?style=flat-square"></a>
  <a href="#reference"><img alt="OpenAI, Claude, Gemini" src="https://img.shields.io/badge/API-OpenAI%20%7C%20Claude%20%7C%20Gemini-22D3EE?style=flat-square"></a>
  <a href="#install"><img alt="Linux, macOS, Windows" src="https://img.shields.io/badge/platform-Linux%20%7C%20macOS%20%7C%20Windows-34D399?style=flat-square"></a>
</p>

<p align="center">
  <a href="#quick-start"><strong>Quick start</strong></a> ·
  <a href="#install"><strong>Install</strong></a> ·
  <a href="#configure"><strong>Configure</strong></a> ·
  <a href="#use-it"><strong>Use it</strong></a> ·
  <a href="#reference"><strong>Reference</strong></a> ·
  <a href="#documentation"><strong>Docs</strong></a>
</p>

---

`shinway` is a self-hosted AI gateway. It puts OpenAI-, Claude-, and Gemini-compatible APIs in front of CLI/OAuth accounts and API-key providers. The project was previously documented as "CLI Proxy API". It is written in Go, ships with a React management panel, and can be embedded as a Go SDK.

| 7 OAuth flows | 11 API-key sections | 3 API families | 1 local port |
| :---: | :---: | :---: | :---: |
| Codex, Claude, Gemini, Kimi, xAI, FreePi, DeepAI | Gemini, Claude, Codex, xAI, NVIDIA, Zen, TokenRouter, OrcaRouter, compatible, Vertex, Interactions | OpenAI, Claude, Gemini | `8317` |

## Quick start

```bash
git clone https://github.com/shinmentakezo07/shinway.git
cd shinway

cp config.example.yaml config.yaml
# Set api-keys and remote-management.secret-key in config.yaml.

go build -o shinway ./cmd/server
./shinway -config config.yaml
```

| Then | Do this |
| --- | --- |
| 1 | Open [http://127.0.0.1:8317/management.html](http://127.0.0.1:8317/management.html) and sign in with your management key. |
| 2 | Add a provider: run an OAuth login command or paste an API key in the panel. |
| 3 | Point a client at `http://127.0.0.1:8317/v1` (OpenAI), `/v1/messages` (Claude), or `/v1beta` (Gemini). |

> **Before exposing it:** replace the template `api-keys`, set a strong `remote-management.secret-key`, and keep `host: "127.0.0.1"` unless you deliberately want LAN or internet access.

## Architecture

<p align="center">
  <img src="assets/readme/architecture.svg" alt="shinway architecture: clients, gateway, upstreams, and side channels" width="100%" />
</p>

A request travels through one predictable path:

1. A client calls an OpenAI-, Claude-, or Gemini-shaped endpoint with a proxy API key.
2. The gateway validates the key and normalizes the request for the target provider.
3. The router selects the best available credential using priority, weights, affinity, and cooldowns.
4. The provider executor calls the upstream API and streams or returns the result.
5. The response is translated back to the client's protocol.
6. Usage is written to SQLite, with optional JSONL and PostgreSQL mirrors.

## What you get

| Building block | What it does |
| --- | --- |
| **Protocol bridge** | Translate between OpenAI Chat Completions/Responses, Anthropic Messages, Gemini `generateContent`/Interactions, Codex, and Antigravity shapes. |
| **Credential pool** | Mix OAuth files and API keys. Use round-robin, weighted round-robin, fill-first, priority, and session affinity. |
| **Failure handling** | Retry across credentials, cool down failing accounts, and fail over without changing the client. |
| **Model control** | Alias, prefix, exclude, or override models per provider. Apply payload default, override, and filter rules. |
| **Operations panel** | Manage providers, credentials, config, logs, usage, plugins, and quotas in one React UI. |
| **Extensibility** | Load C-ABI plugins or embed the whole gateway with the Go SDK. |

## Install

| Option | Best for | Section |
| --- | --- | --- |
| Prebuilt binary | Fastest local start | [Release build](#release-build) |
| Build from source | Local development and custom builds | [Build from source](#build-from-source) |
| Docker | Isolated or server deployment | [Docker](#docker) |

### Release build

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

### Build from source

Install Go 1.26 or newer, then:

```bash
git clone https://github.com/shinmentakezo07/shinway.git
cd shinway

VERSION="$(git describe --tags --always --dirty 2>/dev/null || echo dev)"
COMMIT="$(git rev-parse --short HEAD 2>/dev/null || echo none)"
BUILD_DATE="$(date -u +%Y-%m-%dT%H:%M:%SZ)"

CGO_ENABLED=1 go build -trimpath \
  -ldflags "-s -w -X main.Version=${VERSION} -X main.Commit=${COMMIT} -X main.BuildDate=${BUILD_DATE}" \
  -o shinway ./cmd/server
```

Install it on your `PATH`:

```bash
sudo install -m 0755 shinway /usr/local/bin/shinway
shinway --help
```

Windows PowerShell:

```powershell
go build -trimpath -ldflags "-s -w" -o shinway.exe ./cmd/server
.\shinway.exe -config config.yaml
```

| Target | Build command |
| --- | --- |
| Linux x86_64 | `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o shinway ./cmd/server` |
| Linux arm64 | `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o shinway ./cmd/server` |
| macOS Intel | `CGO_ENABLED=1 GOOS=darwin GOARCH=amd64 go build -o shinway ./cmd/server` |
| macOS Apple Silicon | `CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 go build -o shinway ./cmd/server` |
| Windows x86_64 | `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o shinway.exe ./cmd/server` |

Build with `CGO_ENABLED=1` to load C-ABI plugins. Use `CGO_ENABLED=0` for portable builds without plugin support.

### Docker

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

Or:

```bash
docker compose up -d --build
```

Set `host: "0.0.0.0"` in `config.yaml` when using Docker so the published port reaches the server.

### Verify

```bash
shinway --help
curl -fsS http://127.0.0.1:8317/healthz
```

Expected:

```json
{"status":"ok"}
```

## Configure

Create `config.yaml` next to the binary, or pass a path with `-config`:

```yaml
host: "127.0.0.1"          # local-only access
port: 8317

auth-dir: "~/.cli-proxy-api"

api-keys:
  - "sk-local-change-me"

remote-management:
  allow-remote: false
  secret-key: "change-this-management-key"
```

`config.example.yaml` is the fully commented reference for every provider, retry, routing, plugin, log, and storage option.

| Check | Why |
| --- | --- |
| Replace template `api-keys` | If `your-api-key-1/2/3` remain, the server disables proxy endpoints until they change. |
| Set a management secret | `/v0/management` and `/management.html` return `404` without one. |
| Add one credential | An empty pool means no models can serve requests. |
| Keep `host` local | `127.0.0.1` prevents accidental LAN exposure. |

### Add credentials

```bash
shinway -config config.yaml -codex-login
shinway -config config.yaml -codex-device-login
shinway -config config.yaml -claude-login
shinway -config config.yaml -antigravity-login
shinway -config config.yaml -kimi-login
shinway -config config.yaml -xai-login
```

Add `-no-browser` on a headless machine. Credentials are saved under `auth-dir`, default `~/.cli-proxy-api`.

API-key providers live in YAML sections such as `gemini-api-key`, `claude-api-key`, `codex-api-key`, `xai-api-key`, `nvidia-api-key`, `zen-api-key`, `tokenrouter-api-key`, `orcarouter-api-key`, `openai-compatibility`, and `vertex-api-key`. The panel can add and edit them too.

<details>
<summary><strong>Run as a systemd service</strong></summary>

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

</details>

## Use it

The examples use `http://127.0.0.1:8317` and proxy key `sk-local-change-me`. Replace the model with one from `/v1/models`.

| Client type | Base URL | Accepted key header |
| --- | --- | --- |
| OpenAI | `http://127.0.0.1:8317/v1` | `Authorization: Bearer ...` |
| Anthropic | `http://127.0.0.1:8317` | `x-api-key: ...` |
| Gemini | `http://127.0.0.1:8317/v1beta` | `x-goog-api-key: ...` or `?key=...` |

```bash
curl -s http://127.0.0.1:8317/v1/models \
  -H "Authorization: Bearer sk-local-change-me"
```

<details open>
<summary><strong>OpenAI SDK</strong></summary>

```bash
curl -s http://127.0.0.1:8317/v1/chat/completions \
  -H "Authorization: Bearer sk-local-change-me" \
  -H "Content-Type: application/json" \
  -d '{"model":"gpt-5","messages":[{"role":"user","content":"Hello"}]}'
```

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

</details>

<details>
<summary><strong>Anthropic SDK</strong></summary>

```bash
curl -s http://127.0.0.1:8317/v1/messages \
  -H "x-api-key: sk-local-change-me" \
  -H "anthropic-version: 2023-06-01" \
  -H "Content-Type: application/json" \
  -d '{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Hello"}]}'
```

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

</details>

<details>
<summary><strong>Claude Code</strong></summary>

```bash
export ANTHROPIC_BASE_URL="http://127.0.0.1:8317"
export ANTHROPIC_AUTH_TOKEN="sk-local-change-me"
claude
```

</details>

<details>
<summary><strong>Codex CLI</strong></summary>

```toml
# ~/.codex/config.toml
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

</details>

<details>
<summary><strong>Gemini clients</strong></summary>

```bash
curl -s "http://127.0.0.1:8317/v1beta/models/<gemini-model>:generateContent?key=sk-local-change-me" \
  -H "Content-Type: application/json" \
  -d '{"contents":[{"role":"user","parts":[{"text":"Hello"}]}]}'
```

</details>

## Reference

<details>
<summary><strong>Providers</strong></summary>

### OAuth and file-backed credentials

| Provider | Credential | Login |
| --- | --- | --- |
| OpenAI Codex (GPT models) | OAuth JSON in `auth-dir` | `-codex-login`, `-codex-device-login`, or panel |
| Anthropic Claude Code | OAuth JSON in `auth-dir` | `-claude-login` or panel |
| Google Antigravity (Gemini) | OAuth JSON in `auth-dir` | `-antigravity-login` or panel |
| Kimi | OAuth/token JSON in `auth-dir` | `-kimi-login` or panel |
| xAI Grok | OAuth JSON in `auth-dir` | `-xai-login` or panel |
| FreePi | Token JSON in `auth-dir` | Panel OAuth flow |
| DeepAI | Token JSON in `auth-dir` | Panel OAuth flow |

### API-key and compatible providers

| Config section | Provider |
| --- | --- |
| `gemini-api-key` | Google Generative Language API |
| `interactions-api-key` | Gemini Interactions credentials |
| `claude-api-key` | Anthropic-compatible endpoints, including cloaking options |
| `codex-api-key` | OpenAI Codex/Responses keys, including WebSocket and Alpha Search |
| `xai-api-key` | xAI Grok API |
| `nvidia-api-key` | NVIDIA NIM hosted models |
| `zen-api-key` | OpenCode Zen |
| `tokenrouter-api-key` | TokenRouter |
| `orcarouter-api-key` | OrcaRouter |
| `openai-compatibility` | Any OpenAI Chat Completions-compatible upstream |
| `vertex-api-key` | Vertex AI service-account/compatible credentials |

Each provider entry supports priorities, weights, prefixes, model aliases, excluded models, headers, and a proxy URL. OpenAI-compatible entries also support multiple key entries and model capability hints.

</details>

<details>
<summary><strong>API reference</strong></summary>

All model routes require a proxy API key from `api-keys`. Health, root info, OAuth callbacks, and the management panel do not.

| Method | Path | Purpose |
| --- | --- | --- |
| GET/HEAD | `/healthz` | Health check |
| GET | `/` | Server information |
| GET | `/v1/models` | Unified model list |
| POST | `/v1/chat/completions` | OpenAI Chat Completions |
| POST | `/v1/completions` | OpenAI legacy completions |
| GET/POST | `/v1/responses` | OpenAI Responses and WebSocket |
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
| GET | `/management.html` | Management control panel |

OAuth callbacks use provider-specific ports: Codex `1455`, Claude `54545`, Antigravity `51121`. Override with `-oauth-callback-port` where supported.

</details>

<details>
<summary><strong>Configuration</strong></summary>

| Section | Purpose |
| --- | --- |
| `host`, `port`, `tls` | Listener address and optional HTTPS |
| `api-keys` | Client keys accepted by the proxy |
| `auth-dir` | OAuth/file credential directory |
| `remote-management` | Management key, remote access, panel behavior |
| `plugins` | Plugin loading, store sources, per-plugin config |
| `debug`, `pprof` | Debug logging and optional pprof server |
| `commercial-mode` | Disables high-overhead request logging/middleware |
| `logging-to-file`, `logs-max-total-size-mb`, `error-logs-max-files` | Log destination and rotation |
| `usage-statistics-enabled`, `redis-usage-queue-retention-seconds` | In-memory usage aggregation and queue retention |
| `proxy-url` | Global upstream proxy (`http`, `https`, `socks5`, or `warp` for Cloudflare WARP) |
| `request-retry`, `max-retry-credentials`, `max-retry-interval` | Retry behavior |
| `disable-cooling`, `save-cooldown-status`, `transient-error-cooldown-seconds` | Cooldown behavior |
| `quota-exceeded` | Project/model fallback after quota errors |
| `routing` | Credential strategy and session affinity |
| `oauth-excluded-models`, `oauth-model-alias` | OAuth model filtering and aliasing |
| `payload` | Default/override/filter rules for upstream JSON |
| `codex`, `xai`, `nvidia` | Provider-wide behavior switches |
| `nonstream-keepalive-interval`, `streaming` | Keep-alives for long responses |

### Cloudflare WARP egress

If a provider rejects your VPS address (for example, DeepAI returns `DeepAI is not available with a VPN`), route upstream requests through Cloudflare WARP:

1. Install and start the Cloudflare WARP client for your OS. Register the device once if needed, then enable proxy mode and connect:

   ```bash
   warp-cli registration new   # first run only
   warp-cli mode proxy
   warp-cli connect
   ```

   WARP exposes a SOCKS5 listener on `127.0.0.1:40000`.

2. Set `proxy-url` in `config.yaml` or the management panel:

   ```yaml
   proxy-url: "warp"
   ```

3. Verify the egress address:

   ```bash
   curl --socks5-hostname 127.0.0.1:40000 https://www.cloudflare.com/cdn-cgi/trace
   ```

`warp://host:port` selects a non-default endpoint. When shinway runs in Docker, use `warp://host.docker.internal:40000` with a host gateway entry, or point at a WARP sidecar service name. Per-credential `proxy-url` still wins over the global setting, so a credential can opt out with `proxy-url: "direct"`.

The management panel has a dedicated **Cloudflare WARP** page (`/management.html#/warp`) that shows the active endpoint, reachability, local sidecar health, and a live egress check (IP, `warp=on/plus`, location, latency). It can enable/disable WARP, edit the endpoint, and start/stop/restart a local sidecar. When WARP is enabled with a loopback sidecar endpoint, shinway auto-starts the sidecar if `shinway-warp-start` is in `PATH` (or `SHINWAY_WARP_SIDECAR_CMD` is set); set `SHINWAY_WARP_AUTOSTART=false` to disable that.

For Railway, the simplest path is the single-container mode built into the root image:

- Deploy the repository root.
- Mount one volume at `/data`.
- Set `WARP_ENABLED=true` and `MANAGEMENT_PASSWORD=<your-password>`.
- Generate a domain. The image applies Railway's `PORT` to the config automatically.

The image starts WARP on `127.0.0.1:1080`, seeds `/data/config.yaml` on first boot (generated API key, remote management enabled), and sets `proxy-url: "warp://127.0.0.1:1080"` on every boot so a persisted volume always routes through WARP. Set `SHINWAY_DEFAULT_API_KEY` to pin the data-plane key; `WARP_SOCKS5_PORT` and `WARP_HEALTH_PORT` move the local WARP ports. No second service, private networking, or custom start command is needed.

For Docker or a separate WARP service, use the userspace sidecar in [`deploy/warp`](deploy/warp/README.md). It needs no TUN device or `NET_ADMIN`, exposes SOCKS5 on port `1080`, and works with the Compose override:

```bash
docker compose -f docker-compose.yml -f docker-compose.warp.yml up -d --build
```

Then set `proxy-url: "warp://warp:1080"`. On Railway, you can also deploy `deploy/warp` as a separate service with a volume at `/data` and use `proxy-url: "warp://warp.railway.internal:1080"`.

WARP changes the egress IP, but it is still a VPN-class address. Providers that specifically block VPN ranges may continue to reject it; in that case use a residential or mobile SOCKS5/HTTP proxy instead.

OpenCode Zen free models are special-cased: shinway sends them with the official OpenCode 2.x agent-shaped request (system prompt, tool set, streaming) over a Bun-compatible TLS/HTTP fingerprint and the current v2 `/inference` base URL, prefers the IPv6 WARP egress, and rotates across the local WARP exit pool (`SHINWAY_WARP_POOL_SIZE`, default 2) and both address families on HTTP 429/5xx. This matches the free-tier checks that otherwise answer with "Free usage limit reached".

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
- `session-affinity` binds a session to a credential until it fails or the TTL expires.
- `priority` on provider entries controls preference before the strategy is applied.

### Retries and cooldowns

Retries use codes `403`, `408`, `500`, `502`, `503`, and `504`. Cooldowns remove failing credentials from selection. `transient-error-cooldown-seconds` accepts `0` for the 60-second legacy default and `-1` to disable transient cooldowns.

### Payload rules

`payload` applies gjson/sjson path rules to matching models:

- `default` / `default-raw`: set a value only when missing.
- `override` / `override-raw`: always set a value.
- `filter`: remove paths.

Rules can match model patterns, translator protocol, source protocol, headers, and payload conditions.

</details>

<details>
<summary><strong>Management API and usage analytics</strong></summary>

Management is mounted at `/v0/management` when a secret is configured in YAML or via `MANAGEMENT_PASSWORD`.

| Area | Endpoints |
| --- | --- |
| Configuration | `GET/PUT /config`, `GET/PUT /config.yaml`, `/latest-version` |
| API keys | `/api-keys`, `/api-key-usage` |
| Provider credentials | `/gemini-api-key`, `/claude-api-key`, `/codex-api-key`, `/xai-api-key`, `/nvidia-api-key`, `/zen-api-key`, `/tokenrouter-api-key`, `/orcarouter-api-key`, `/openai-compatibility`, `/vertex-api-key`, `/interactions-api-key` |
| OAuth credentials | `/auth-files`, `/auth-files/models`, `/oauth-model-alias`, `/oauth-excluded-models`, `*-auth-url` |
| Usage | `/usage-stats`, `/usage-records`, `/usage-queue` |
| Logs | `/logs`, `/request-log`, `/request-error-logs` |
| Runtime settings | `/debug`, `/logging-to-file`, `/proxy-url`, `/routing/strategy`, `/request-retry`, `/ws-auth` |
| Plugins | `/plugins`, `/plugin-store`, `/plugins/:id/config` |

```bash
curl http://127.0.0.1:8317/v0/management/config \
  -H "Authorization: Bearer YOUR_MANAGEMENT_KEY"
```

The panel at `/management.html` covers dashboard, providers, auth files, OAuth, quota, usage, plugins, config, logs, and system pages.

Usage is recorded even when `usage-statistics-enabled` is false; that flag only controls in-memory aggregation and the management queue.

| Store | Location |
| --- | --- |
| SQLite (WAL) | `db/usage.db` |
| JSON Lines mirror | `db/usage.jsonl` |
| PostgreSQL mirror | `usage_records` when `PGSTORE_DSN` is set |

Records include provider, model, alias, endpoint, API key, auth file, input/output/reasoning/cache tokens, latency, TPS, and TTFT. Purge old rows:

```bash
curl -X DELETE "http://127.0.0.1:8317/v0/management/usage-records?before=<unix-ms>" \
  -H "Authorization: Bearer YOUR_MANAGEMENT_KEY"
```

The database follows the server's working directory, not `auth-dir`. Keep the working directory or mounted `db/` stable to preserve history.

</details>

<details>
<summary><strong>Plugins</strong></summary>

The plugin host loads trusted in-process shared libraries that implement the C ABI and JSON method protocol.

```bash
go build -buildmode=c-shared -o plugin.so ./path/to/plugin
```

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
```

Capabilities include executors, translators, normalizers, thinking appliers, auth providers, model routers, schedulers, request interceptors, lifecycle hooks, usage observers, CLI flags, management routes, resources, and host callbacks. Built-in flags and routes take precedence. See `examples/plugin/` for Go, C, and Rust examples.

</details>

<details>
<summary><strong>Terminal UI and Go SDK</strong></summary>

```bash
# Management client against a running server
shinway -config config.yaml -tui

# Embedded server plus TUI
shinway -config config.yaml -tui -standalone
```

The TUI provides dashboard, auth, config, keys, logs, and OAuth tabs. Standalone mode binds the configured port and generates an ephemeral management password.

The Go SDK reuses the same config, auth, watcher, translation, and executor layers:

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

</details>

<details>
<summary><strong>Storage backends and Home mode</strong></summary>

| Backend | Environment variables |
| --- | --- |
| PostgreSQL | `PGSTORE_DSN`, `PGSTORE_SCHEMA`, `PGSTORE_LOCAL_PATH` |
| Git repository | `GITSTORE_GIT_URL`, `GITSTORE_GIT_USERNAME`, `GITSTORE_GIT_TOKEN`, `GITSTORE_GIT_BRANCH`, `GITSTORE_LOCAL_PATH` |
| S3-compatible object store | `OBJECTSTORE_ENDPOINT`, `OBJECTSTORE_ACCESS_KEY`, `OBJECTSTORE_SECRET_KEY`, `OBJECTSTORE_BUCKET`, `OBJECTSTORE_LOCAL_PATH` |

Postgres takes precedence over object storage, which takes precedence over Git.

Home mode connects an edge server to a control plane:

```bash
shinway -home-jwt "$HOME_JWT"
```

The JWT bootstraps mTLS and fetches configuration and plugin state. Local stores and the local management API are disabled in Home mode. Use `-home-disable-cluster-discovery` to keep the JWT's configured address.

</details>

<details>
<summary><strong>Files, security, and troubleshooting</strong></summary>

| Path | Contents |
| --- | --- |
| `config.yaml` | Active configuration |
| `<auth-dir>/` | OAuth and token JSON files; default `~/.cli-proxy-api` |
| `db/usage.db`, `db/usage.jsonl` | Usage analytics and mirror |
| `logs/` | Application and request logs |
| `plugins/` | Plugin shared libraries |
| `web/` | React panel source; `web/dist/index.html` after a build |

**Security**

- Bind to `127.0.0.1` for local-only use.
- Use long, random values for `api-keys` and the management secret.
- Keep `remote-management.allow-remote: false` unless you need remote panel access.
- Terminate TLS before sending credentials over an untrusted network.
- Treat plugin shared libraries as trusted code; they run in-process.
- Protect `config.yaml` and `auth-dir`; both contain credentials.

| Symptom | Fix |
| --- | --- |
| `/v0/management` returns `404` | Set `remote-management.secret-key` or `MANAGEMENT_PASSWORD`. |
| Model requests return `401` | The client key does not match `api-keys`. |
| Proxy disabled at startup | Replace template keys `your-api-key-1/2/3`. |
| Empty model list | No provider credentials are loaded. Add a key or run an OAuth login. |
| `address already in use` | Another process uses `8317`. Change `port` or stop it. |
| Panel missing | Build `web/` or set `MANAGEMENT_STATIC_PATH`. |
| Usage history disappeared | The server ran from a different working directory. |
| Plugin will not load | Rebuild with `CGO_ENABLED=1` or match the plugin OS/architecture. |

</details>

<details>
<summary><strong>Development and project layout</strong></summary>

```bash
go build -o shinway ./cmd/server
go test ./...

cd web
bun install --frozen-lockfile
bun run dev      # Vite dev server
bun run verify   # tests + lint + type-check + production build
```

| Flag | Purpose |
| --- | --- |
| `-config` | Configuration file path |
| `-password` | Local management password for embedded/TUI use |
| `-tui`, `-standalone` | Terminal UI modes |
| `-local-model` | Use embedded model catalogs |
| `-codex-login`, `-codex-device-login` | Codex OAuth flows |
| `-claude-login`, `-antigravity-login`, `-kimi-login`, `-xai-login` | Other OAuth flows |
| `-no-browser`, `-oauth-callback-port` | Headless and callback-port controls |
| `-vertex-import`, `-vertex-import-prefix` | Import Vertex credentials |
| `-home-jwt`, `-home-disable-cluster-discovery` | Home mode |

| Path | Role |
| --- | --- |
| `cmd/server` | Main binary: flags, config, stores, logins, TUI/server startup |
| `internal/api` | Gin server, routes, middleware, management API |
| `internal/auth` | Provider OAuth/login implementations |
| `internal/config` | Config types, parsing, validation, defaults |
| `internal/registry` | Model catalog registry and updaters |
| `internal/runtime/executor` | Provider executors |
| `internal/translator` | Protocol translation |
| `internal/pluginhost` | Plugin loading, ABI adapters, routing |
| `internal/usagestore` | SQLite usage store and mirrors |
| `sdk/shinway` | Embeddable service builder and lifecycle |
| `web/` | React + TypeScript management panel |
| `examples/` | SDK and plugin examples |
| `docs/` | SDK reference documentation |

CI builds `./cmd/server`; the release workflow builds cross-platform binaries, and the Docker workflow publishes multi-architecture images.

</details>

## Documentation

- [SDK usage](docs/sdk-usage.md)
- [SDK advanced: executors and translators](docs/sdk-advanced.md)
- [SDK access providers](docs/sdk-access.md)
- [SDK watcher](docs/sdk-watcher.md)
- [Plugin examples](examples/plugin/README.md)
- [Example configuration](config.example.yaml)

## License

MIT. See [LICENSE](LICENSE).
