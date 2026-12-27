# CLIProxy OpenCode Unlimited

This CLIProxy plugin lists zero-cost OpenCode chat models and manages a separate IPv4/IPv6 proxy pool. It does not configure a global proxy or launch OpenCode, WARP or Tor.

**Access limitation:** Free-tier availability is controlled by OpenCode and may change or be rate-limited independently of model discovery. The plugin uses the upstream `Bearer public` credential and an OpenCode 2.x agent-shaped request; it does not store a user OpenCode API key. A listed model is not a guarantee of successful inference.

## Configure the plugin

1. Merge [`config.example.yaml`](config.example.yaml) into the existing CLIProxy `plugins.configs` map. Keep `plugins.enabled: true` and all other plugin entries.
2. `route_mode: direct` is the default and sends requests through the CLIProxy container's normal egress. Set `route_mode: proxy_pool` to use the selected IPv4/IPv6 proxy pool; the saved pool remains available in either mode.
3. Build the shared library using the command below and restart CLIProxy once so it loads the plugin.
4. In **OpenCode Proxy → Активный маршрут**, select **Direct** for direct egress or **Прокси** to use the active pool. The panel saves only `route_mode` through CLIProxy's plugin config API and waits for `/status` to confirm the new mode. Direct keeps saved pools and manual tests available, but disables scheduled checks and automatic switching. Select a nonempty family before enabling the proxy route.
5. Leave `project_id` empty for a fresh 40-character request-scoped project ID (the public-route default); set it only when intentionally matching an existing OpenCode project. A fixed project ID can share an upstream free-tier allowance across requests.

The catalog endpoint is `https://opencode.ai/inference/v1/models`. Refresh filters for chat-completions support and known zero input and output prices. Startup can seed `opencode/deepseek-v4.1-flash-free` (**DeepSeek V4.1 Flash 1214 Free**) even when it is missing from the cache. Listing the model does not test the chat-completions endpoint at `https://opencode.ai/inference/openai/v1`.

For `opencode.ai`, the plugin uses a Bun-shaped uTLS ClientHello profile and sends OpenCode 2.x JSON with the CLI system prompt, official tool definitions, an opaque mapping for client tool names, and a request-scoped project ID when none was configured. Anonymous requests use upstream SSE; non-streaming callers receive an aggregated JSON completion. This follows the working v2 anonymous path in [opencode2api v1.5.2](https://github.com/jasonxu114514/opencode2api), not a claim that upstream limits cannot change. The embedded `opencode_prompt_v2.txt` and `opencode_tools.json` come from that GPL-3.0 project; see [`third_party/opencode2api-LICENSE`](third_party/opencode2api-LICENSE).

## Build

From the CLIProxy project root:

```sh
docker run --rm -v "$PWD":/src -w /src/plugin-src/cliproxy-opencode-unlimited golang:1.26.8-bookworm go build -buildmode=c-shared -o /src/plugins/cliproxy-opencode-unlimited.so .
```

The Go tool also writes `plugins/cliproxy-opencode-unlimited.h`. The repository compose setup mounts `./plugins` and `./data` into CLIProxy.

## Proxy pools

- Add one entry per line in `host:port:user:password` or `host:port` form. IPv6 proxy endpoints may use `[2001:db8::1]:port:user:password`.
- `auto` tries SOCKS5 first and falls back to HTTP CONNECT on transport failure; choose `http` or `socks5` when known.
- IPv4/IPv6 labels describe the expected **egress IP family**, not the address family of the proxy endpoint. The panel test reports the observed exit IP and whether it matches the selected family.
- Proxy credentials stay server-side in `data/cliproxy-opencode-unlimited/state.json`; the directory is mode `0700` and the file is mode `0600`. API responses expose safe endpoint labels only.
- Adding/removing entries, changing family, and manual rotation apply to the running plugin immediately.

## OpenCode Proxy health

In `proxy_pool` mode the plugin checks the active exit through `https://api64.ipify.org?format=json` on startup, after a route change and every 30 seconds. The 5-second budget covers all transports together. A missed check switches to the next proxy in the same family immediately. An incorrect address family, invalid response or error status from the check service is a warning instead. A manual test never triggers a switch. Direct mode performs no automatic checks.

The panel's **Проверить все** action sends `POST /pool/test` with `{"all":true}`. The server returns 202, coalesces repeated clicks, and checks both families with up to four workers. `GET /pool` exposes `testing` and each entry's last `probe` (state, time, optional latency and exit IP). Measurements are held in memory by node ID across panel reloads and route changes. In `proxy_pool` mode a separate background pass checks reserves on startup and every 30 seconds; only the scheduled active-route check can trigger ping-based failover. Individual `family`/`id` tests are still supported.

The 11th consecutive proxy transport failure also switches the route. A completed proxied request clears that count; a successful ping does not. Client cancellations and provider rejections do not count as transport failures. Health switches preserve quota bookkeeping, do not replay requests and release only the failed route's conversation bindings. If no untried exit remains, monitoring continues on the last route until the next check cycle.

`GET /status` returns `health` with the current state, proxy ID, consecutive errors, optional timestamps and latency, safe reason code and most recent health switch. This data is in memory; the selected exit persists. The visible panel reads status every 2 seconds and refreshes the pool and model list every 7 seconds. Changing the displayed family only previews the list; use the explicit activation action or add entries to select a pool.

## Interpreting rejections

In `proxy_pool` mode, a named upstream `FreeUsageLimitError` with an eligible alternate exit advances the existing cooldown-managed pool and retries **once** before returning a refusal. A generic 429, a single proxy, direct mode, and errors after streaming has delivered output do not trigger an automatic switch. HTTP errors preserve the upstream status, even if the body is truncated. A numeric `Retry-After` delay is included in the diagnostic message for 429, not forwarded as an RPC header.

When HTTP succeeds but a JSON or SSE envelope contains an error, the message identifies that source. The plugin maps recognized limit errors to 429 and other in-band errors to 502 for the host. Once streaming starts, it closes the stream with a sanitized error instead of replaying partial text or forwarding the raw error event.

`go test -run TestRPCReportsRejectionSourceWithoutReplaying` uses an isolated loopback server and synthetic requests to verify refusals. `OPENCODE_LIVE_TEST=1 go test -run '^TestLiveFreeChat'` additionally checks real public inference; it is opt-in because it sends a request upstream and may use free quota.

For one-off comparison, set `OPENCODE_REQUEST_DUPLICATE_PATH` in the CLIProxy container. The plugin atomically writes the prepared outgoing JSON body to that path with mode `0600`; the feature is disabled when the variable is unset. The body includes the caller's messages, so enable it only for the specific test request and remove the fixture afterwards.

## Panel and management API

The embedded Russian management panel uses the existing CLIProxy management bearer and same-origin plugin resources. It shows the configured route, both pools, test and manual rotation controls, and the model list. `provider_ready` describes local routing prerequisites only. `auto_swap` is true only in `proxy_pool` mode with at least two exits in the active family; the existing rotation cooldown may still temporarily defer a hop. Management routes are registered under `/v0/management/plugins/cliproxy-opencode-unlimited/`; the page resource is `/v0/resource/plugins/cliproxy-opencode-unlimited/admin`.
