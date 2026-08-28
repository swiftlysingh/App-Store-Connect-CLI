# Request-safe app operations

## Scope

The first hosted-control-plane slice extracts `asc apps list` and `asc apps view`
from CLI orchestration into typed operations under `internal/operations`. The CLI
keeps parsing flags and rendering output, while each operation accepts a
request-scoped client and returns the existing typed ASC response.

This does not add a compatibility layer for the old TypeScript MCP server. The
hosted server is greenfield and will expose schemas derived from operation
descriptors.

## Existing command behavior

- `asc apps list [flags]` and the directly executable `asc apps [flags]` call
  `GET /v1/apps` and return `AppsResponse`.
- `asc apps view --id APP_ID` calls `GET /v1/apps/{id}` and returns
  `AppResponse`.
- Both commands support JSON, table, and Markdown output through the existing
  CLI renderer. Data stays on stdout and diagnostics stay on stderr.
- List filters, sparse fields, includes, sorting, pagination, and existing exit
  behavior remain owned by the current CLI surface.

The OpenAPI source of truth is `docs/openapi/latest.json`, with the two paths
indexed in `docs/openapi/paths.txt`. Both operations are read-only and have no
request body.

## Boundary

The operation input records normalized filter values and pagination intent. A
small client interface exposes only the ASC methods the operations use. The
caller supplies that client per request, so operation execution does not read
process-global credentials, output settings, or writers.

The operation validates programmatic input before calling the client. The CLI
continues to provide flag-specific diagnostics before translating its values to
the typed input.

## Tests and verification

- Real-client tests assert option translation, pagination, and typed response
  decoding. Fake-client tests cover rejection before I/O and cancellation
  propagation.
- Existing CLI tests and command help characterize the unchanged CLI surface.
- Focused package tests run before the repository build, format, docs, lint,
  and full test gates.
- No live Apple call is required because this is a request-boundary refactor.

## Alternatives

Calling `cmd.Run` in process would preserve global credentials, stdout, and
signal handling, so it is not request-safe. Copying the ASC client into a new
repository would create a second implementation. Keeping the typed operations
inside this module lets the CLI and future MCP adapter share one implementation
without either compromise.
