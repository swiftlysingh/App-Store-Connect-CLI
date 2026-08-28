# Public MCP server boundary

## Scope

Expose ASC operations through a public `mcpserver` package that the hosted Go
control plane can import. The package owns MCP schemas, protocol adaptation,
operation dispatch, and conversion of typed operation results. It does not own
WorkOS, Vault, Postgres, Render, browser sessions, or admin UI behavior.

This is a greenfield interface. It does not preserve the TypeScript server's
tool schemas, cursor format, error envelopes, or legacy protocol behavior.
Compatibility aliases may remain visible in the source inventory, but they are
not automatically exposed as hosted tools.

## SDK lock

Use `github.com/modelcontextprotocol/go-sdk` `v1.7.0`, whose verified annotated
tag is `25cb00203c6b693780f602ab4041c06f7f4b9570` and release commit is
`bc72835f62eb94d0fb484439f886b6885b075f36`.

The canonical protocol is MCP `2026-07-28`. Streamable HTTP is stateless,
request cancellation is propagated, and request bodies are bounded. The SDK
also negotiates older protocols; the project neither advertises compatibility
as a feature nor adds compatibility-only code. Conformance against the frozen
`2026-07-28` requirement set is the release gate.

## Public API

The public entry point returns an `http.Handler` configured with the official
SDK. Host middleware authenticates the request and attaches an immutable
principal before MCP dispatch. Construction accepts narrow interfaces for:

- resolving a credential lease for a principal, organization, operation, and
  optional app;
- authorizing the exact operation and optional app identifier;
- recording a sanitized audit outcome;
- observing bounded request and operation metrics.

A credential lease provides the key ID, issuer ID, and private-key bytes only
for the duration of one authorized operation. The server clears its byte slice
and closes the lease on normal and panic paths before audit runs. Credential
material is never a tool argument, result, log field, audit field, or schema
value.

The host cannot pass an ASC client, raw command arguments, a URL, or a file path
through this boundary. The server constructs request-scoped clients and calls
typed operations directly.

## Initial tool slice

The first slice exposes two new, strict read tools backed by the shared app
operations:

- `asc_apps_list`
- `asc_apps_view`

Inputs and outputs are generated from Go types. Unknown fields are rejected.
Provider pagination URLs remain server-side; an MCP cursor is opaque,
authenticated, scoped to the principal and operation, and bounded. A raw Apple
`links.next` URL is never accepted from or returned to the client.

The next slice adds the compact catalog tools. It does not register one MCP
tool for every CLI command.

## Transport and errors

- `server/discover` is supplied by the SDK.
- Short results use JSON responses.
- Progress uses request-scoped SSE only where the SDK and client both support
  it.
- Provider failures become structured, sanitized errors with a stable category
  and retry classification.
- Hosted provider responses are bounded before decoding. The initial app list
  also rejects more than 200 resources even if a provider ignores its limit.
- Provider content is marked `external_untrusted` before it can enter model
  context.
- Service health remains ordinary HTTP at `/livez` and `/readyz`; MCP ping is
  not a health check in the modern protocol.

MCP Tasks are not in SDK `v1.7.0`. They remain a later adapter over the durable
job API and require separate extension tests.

## Verification

- typed handler unit tests with fake credential, policy, audit, and Apple HTTP
  boundaries;
- schema tests that reject unknown or unbounded input;
- cancellation and credential-lease cleanup tests;
- secret-canary and provider-data redaction tests;
- stateless concurrent-request and race tests;
- official MCP conformance pinned to requirements `2026-07-28`;
- a real host import test before `/mcp` becomes ready.
