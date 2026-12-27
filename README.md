# CLIProxy OpenCode Unlimited

A standalone CLIProxyAPI plugin for OpenCode free chat models. It emulates OpenCode v2.4.5 request identity headers, uses the public free-model route, and sends inference through a selected IPv4/IPv6 proxy pool.

## Repository contents

The plugin source is in [`plugin-src`](plugin-src/README.md). The repository tracks source, tests, the embedded management panel, and a non-secret configuration example. Runtime state, proxy credentials, logs, API keys, captures, and compiled libraries are excluded by `.gitignore`.

## Verify and build

From the repository root:

```sh
docker run --rm -v "$PWD":/src -w /src/plugin-src golang:1.26.8-bookworm go test -race ./...

docker run --rm -v "$PWD":/src -w /src/plugin-src golang:1.26.8-bookworm go build -buildmode=c-shared -o /src/cliproxy-opencode-unlimited.so .
```

Merge [`plugin-src/config.example.yaml`](plugin-src/config.example.yaml) into the CLIProxyAPI `plugins.configs` map and install the generated shared library in the CLIProxyAPI plugins directory. The plugin keeps proxy credentials in runtime state and does not commit them to this repository.

## Free model

The default free model is `opencode/deepseek-v4.1-flash-free`. The upstream endpoints are configured in source; do not put credentials or live proxy URLs in source, issues, or commits.
