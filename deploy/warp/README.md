# Cloudflare WARP SOCKS5 sidecar

A small userspace WARP proxy for shinway. It registers a Cloudflare WARP
account with `wgcf`, turns the generated WireGuard profile into a SOCKS5
listener with `wireproxy`, and persists the account in `/data`.

It does **not** need `/dev/net/tun`, `NET_ADMIN`, or a kernel WireGuard module,
so it works in ordinary Docker containers and on Railway.

## Single-container mode (Railway)

The root shinway image can run both processes in one container. This is the
simplest Railway setup:

- Deploy the repository root.
- Mount one volume at `/data`.
- Set `WARP_ENABLED=true` and `MANAGEMENT_PASSWORD=<your-password>`.
- Generate a domain. Railway's `PORT` is applied to the config automatically.

The entrypoint starts WARP on `127.0.0.1:1080`, waits for `/readyz`, then starts
shinway with `-config /data/config.yaml`. On first boot it seeds that config
with `auth-dir: /data/auths`, remote management enabled, and a generated API
key. Every boot it writes `proxy-url: warp://127.0.0.1:1080` and enables remote
management, so a volume that already has a config file still routes through
WARP and exposes the panel. Set
`SHINWAY_DEFAULT_API_KEY` to pin the data-plane API key across restarts.

No second service, private networking, or custom start command is required.

The management panel's **Cloudflare WARP** page (`/management.html#/warp`) shows
the configured endpoint, reachability, sidecar health, and an egress test, and
can edit the endpoint or start/stop the local sidecar. Outside the container,
install `shinway-warp-start` (or set `SHINWAY_WARP_SIDECAR_CMD`) so shinway can
auto-start the local sidecar when WARP is enabled and the endpoint is down.

## Docker

Build and run the sidecar:

```bash
docker build -t shinway-warp ./deploy/warp
docker run -d --name shinway-warp \
  -p 127.0.0.1:1080:1080 \
  -v shinway-warp-data:/data \
  shinway-warp
```

Wait for the first WARP registration, then verify:

```bash
curl --socks5-hostname 127.0.0.1:1080 \
  https://www.cloudflare.com/cdn-cgi/trace | grep warp
```

You want `warp=on` (or `warp=plus`).

### With the shinway Compose stack

Use the override file:

```bash
docker compose -f docker-compose.yml -f docker-compose.warp.yml up -d --build
```

Then point shinway at the sidecar in `config.yaml`:

```yaml
proxy-url: "warp://warp:1080"
```

`warp://` is rewritten to `socks5://` by shinway, so both forms work:

```yaml
proxy-url: "socks5://warp:1080"
```

To route only one provider through WARP, set `proxy-url: "warp"` or
`proxy-url: "socks5://warp:1080"` on that credential instead of globally.

## Two-service Railway setup

If you prefer to keep WARP in its own service, deploy the sidecar in the same
Railway project as shinway:

1. Create a new service from this repository and set its **root directory** to
   `deploy/warp`. Railway will use `deploy/warp/Dockerfile` and
   `deploy/warp/railway.toml`.
2. Attach a volume mounted at `/data`. This keeps the WARP account and
   WireGuard profile across restarts.
3. Do **not** generate a public domain for this service. Shinway reaches it
   over private networking.
4. Railway injects `PORT`; the sidecar uses that port for its `/readyz` health
   endpoint. The SOCKS5 listener stays on `1080`. If Railway does not inject
   `PORT`, set `PORT=9080` in the service variables so the healthcheck can
   reach the sidecar.
5. In the shinway service, set:

   ```yaml
   proxy-url: "warp://warp.railway.internal:1080"
   ```

   Replace `warp` with the Railway service name if you choose a different one.

Verify from the shinway service:

```bash
curl --socks5-hostname warp.railway.internal:1080 \
  https://www.cloudflare.com/cdn-cgi/trace | grep warp
```

The shinway service itself deploys from the repository root. Railway builds the
root `Dockerfile`; if the domain does not auto-detect port `8317`, set the
target port to `8317`. Attach one volume at `/shinway` and point `auth-dir` at a
directory inside it, for example `/shinway/auths`.

## Environment variables

| Variable | Default | Description |
| --- | --- | --- |
| `SOCKS5_PORT` | `1080` | SOCKS5 listener port |
| `HTTP_PORT` | `0` | Optional HTTP proxy port; `0` disables it |
| `BIND_ADDR` | `0.0.0.0` | Listener address |
| `HEALTH_PORT` | `$PORT` or `9080` | Port for wireproxy's `/readyz` and `/metrics` |
| `HEALTH_HOST` | `127.0.0.1` | Host used for local readiness checks |
| `WARP_MTU` | `1280` | WireGuard MTU, 576-1420 |
| `WARP_LICENSE_KEY` | empty | Optional WARP+ license key, applied once |
| `WARP_RESOLVE_STRATEGY` | `ipv4` | Endpoint DNS preference: `ipv4`, `ipv6`, or `auto` |
| `WARP_ENDPOINT` | empty | Optional endpoint override, for example `162.159.192.1:2408` |
| `DATA_DIR` | `/data` | Persistence directory |

Single-container mode also accepts `SHINWAY_DEFAULT_API_KEY`,
`WARP_SOCKS5_PORT` (default `1080`), and `WARP_HEALTH_PORT` (default `9080`).

## Security notes

- Never expose the SOCKS5 port on a public interface. Bind it to localhost or
  keep it on a private Docker/Railway network.
- The sidecar is an open proxy if reachable by untrusted clients.
- `wgcf` is an unofficial Cloudflare WARP client and is not affiliated with
  Cloudflare.

## Caveats

- WARP changes the egress IP, but it is still a VPN-class address. Providers
  that block VPN ranges may continue to reject it.
- The sidecar needs outbound UDP to Cloudflare's WARP endpoints. If your
  platform blocks outbound UDP, the WireGuard tunnel cannot come up. Check the
  container logs and `/readyz`.
- A freshly registered WARP account can take a few seconds to become usable.
  The entrypoint restarts wireproxy up to three times if the tunnel is not
  ready within 20 seconds, which recovers a stalled first handshake.
- If the persisted WARP account is missing, the WireGuard profile is
  regenerated from the new account instead of reusing a stale one.
- The default resolver strategy is `ipv4` because many container runtimes have
  no routable IPv6. The entrypoint also resolves and pins the WARP endpoint to
  an IPv4 literal, so a container that advertises IPv6 but has no IPv6 route
  cannot stall the handshake. Set `WARP_RESOLVE_STRATEGY=auto` or `ipv6` if
  your host has working IPv6.
- `wireproxy` supports TCP proxying. The provider APIs shinway calls use HTTPS
  over TCP, so this is sufficient.
