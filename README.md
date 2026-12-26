# CLIProxy OpenCode Egress

A standalone source package for the `opencode-egress` plugin targeting CLIProxyAPI v8.0.16. It exposes OpenCode chat models, sends requests only through a selected per-request HTTP/SOCKS5 proxy pool, and rotates on OpenCode quota responses while a retry is safe.

## Source

The plugin module is in [`plugin-src`](plugin-src/README.md). It contains the Go C-ABI plugin, embedded Russian management panel, tests, and a non-secret configuration example. No built `.so`, runtime state, proxy credentials, or API key is tracked in this repository.

## Verify and build

From the repository root:

```sh
docker run --rm -v "$PWD":/src -w /src/plugin-src golang:1.26.8-bookworm go test -race ./...

docker run --rm -v "$PWD":/src -w /src/plugin-src golang:1.26.8-bookworm go build -buildmode=c-shared -o /src/opencode-egress.so .
```

Install the generated `.so` as `plugins/opencode-egress.so` in the CLIProxyAPI project, copy the `plugin-src` module into that project's `plugin-src/opencode-egress` directory, then merge `plugin-src/config.example.yaml` into its `plugins.configs` map, and restart CLIProxy once to load the plugin. Then enter the OpenCode API key in the authenticated plugin panel. The key is persisted only in the mounted plugin state file with mode `0600`; it is never returned to the browser. Pool and key changes afterward apply without another restart.

## DeepSeek test model

The OpenCode catalog currently includes `opencode/deepseek-v4.1-flash` and free variants such as `opencode/deepseek-v4.1-flash-free`. Live inference still requires an OpenCode API key saved through the panel. Do not put that key in chat, source, or this repository.
