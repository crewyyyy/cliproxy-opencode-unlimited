# OpenCode egress

CLIPROXY plugin `opencode-egress` is a plugin-owned OpenCode provider with a request-scoped proxy pool, an authenticated management panel, and OpenHop-style quota rotation. It does not configure a global proxy and does not use WARP or Tor.

## Configure the plugin

1. Merge [`config.example.yaml`](config.example.yaml) into the existing CLIProxy `plugins.configs` map. Keep the existing `plugins.enabled: true` setting and all other plugin entries.
2. Build the shared library using the command below and restart CLIProxy once so it loads the plugin.
3. Open **OpenCode egress**, paste the OpenCode API key into the password field, and save it. The key is persisted only in `data/opencode-egress/state.json` with mode `0600`; the panel reports only whether a key is saved and never reads it back. Clearing the field removes the saved key.
4. Add or select a proxy pool. Pool, family, key, and rotation changes apply at runtime without a plugin restart or dashboard reload.

The plugin sends requests to `https://opencode.ai/inference/openai/v1` and fetches the catalog from `https://opencode.ai/inference/v1/models`, through the selected proxy. Models are exposed under `opencode/`; only chat-completions-capable chat models are listed. The last valid catalog is cached under the plugin data directory and survives a restart.

## Build

From the CLIProxy project root:

```sh
docker run --rm -v "$PWD":/src -w /src/plugin-src/opencode-egress golang:1.26.8-bookworm go build -buildmode=c-shared -o /src/plugins/opencode-egress.so .
```

The Go tool also writes `plugins/opencode-egress.h`. The repository's compose setup already mounts `./plugins` and `./data` into CLIProxy.

## Proxy pools

- Add one entry per line in `host:port:user:password` or `host:port` form. IPv6 proxy endpoints may use `[2001:db8::1]:port:user:password`.
- `auto` tries SOCKS5 first and falls back to HTTP CONNECT on transport failure; select `http` or `socks5` when the endpoint type is known.
- IPv4/IPv6 labels describe the expected **egress IP family**, not the address family of the proxy endpoint. The panel's test action reports the observed exit IP and whether it matches the selected family.
- Proxy credentials and the OpenCode API key are stored in the mounted data directory with restrictive permissions. API responses expose safe endpoint labels and a key-configured boolean only.
- Adding/removing entries, changing the family, and manual rotation update the running plugin immediately.

## Automatic rotation

A 429 from this OpenCode provider, or a recognized free-tier quota signature, rotates to the next entry in the request's starting egress family. The same request is retried while replay is safe. A stream is never replayed after its first client-visible event; a late quota error rotates the next request instead. The request keeps its original egress family even if the panel switches families mid-flight.

The rotation guard follows the OpenHop timing policy: 75-second normal cooldown, a 180-second re-limit window, 12-second hunt gap, three failed hops before pausing for three minutes. Adding a new entry or manually rotating clears the pause. Pool index and rotation state change atomically.

## Panel and management API

The embedded Russian panel uses the existing CLIProxy management bearer key and same-origin plugin resources. It shows provider readiness, key-saved status, active route, both pools, test/rotate controls, model catalog state, and quota backoff. Its API routes are registered under `/v0/management/plugins/opencode-egress/`; the page resource is `/v0/resource/plugins/opencode-egress/admin`.

The plugin owns the OpenCode HTTP transport and does not delegate request bodies to the native provider executor. It does not log request/response bodies or authorization headers. Tests use synthetic keys and local transports; they do not contact the supplied external proxies or OpenCode. The live CLIProxy container was not restarted during verification.
