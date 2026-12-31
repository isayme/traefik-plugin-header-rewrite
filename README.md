# traefik-plugin-header-rewrite

![Github Actions](https://img.shields.io/github/actions/workflow/status/isayme/traefik-plugin-header-rewrite/ci.yml?style=flat-square&branch=master)
![Go Version](https://img.shields.io/github/go-mod/go-version/isayme/traefik-plugin-header-rewrite?style=flat-square)
![GitHub Tag](https://img.shields.io/github/v/tag/isayme/traefik-plugin-header-rewrite)

A Traefik plugin to modify request and response HTTP headers.

## Operations

Header names are matched case-insensitively.

| Operation | Behavior |
| --- | --- |
| `add` | Always appends a new header value, whether or not the header already exists. |
| `set` | Replaces all existing values, or adds the header if it does not exist. |
| `replace` | Replaces all existing values only when the header exists; does nothing otherwise. |
| `remove` | Removes every header whose name matches the glob pattern (`path.Match` syntax, e.g. `X-Forwarded-*`). |

Rules are applied in the order they are declared.

Request rules targeting `Host` update the request's `Host` field as well, so the rewritten value is used when forwarding the request to the upstream service.

## Configuration

```yaml
http:
  middlewares:
    my-header-rewrite:
      plugin:
        header-rewrite:
          request:
            - op: set
              key: 'Cache-Control'
              value: 'no-cache'
            - op: add
              key: 'X-Server'
              value: 'my-server'
            - op: remove
              key: 'X-Forwarded-*'
          response:
            - op: set
              key: 'Cache-Control'
              value: 'no-cache'
            - op: remove
              key: 'Cache-Control'
```

### Rule fields

- `op` (required): `add`, `set`, `replace`, or `remove`.
- `key` (required): header name; for `remove`, a glob pattern.
- `value`: header value for `add`, `set`, and `replace` (may be empty). Ignored for `remove`.

Request rules run before the downstream handler. Response rules run immediately before the final response headers are sent (when `WriteHeader` is called, or before the first `Write`/`Flush`).

Invalid configuration (unknown `op`, empty `key`, malformed `remove` glob) makes middleware creation fail.

## Traefik setup

The repository provides the plugin manifest in `.traefik.yml`.

Plugin catalog / managed plugin:

```yaml
experimental:
  plugins:
    header-rewrite:
      moduleName: github.com/isayme/traefik-plugin-header-rewrite
      version: v0.0.1
```

Local development plugin:

```yaml
experimental:
  localPlugins:
    header-rewrite:
      moduleName: github.com/isayme/traefik-plugin-header-rewrite
```

## Development

```bash
go vet ./...
go test ./...
```

Integration tests (requires Docker and `jq`):

```bash
./test/test.sh
```

Set `KEEP_ENV=1` to keep the Docker Compose environment running, or `SKIP_COMPOSE=1` to test against an already running environment.
