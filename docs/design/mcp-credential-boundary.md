# MCP credential boundary

## Scope

This change tightens the public `mcpserver` boundary used by the hosted control
plane. It covers the two existing App Store Connect read operations:
`apps.list` and `apps.view`. There is no CLI command or TypeScript compatibility
surface in this change.

The server, not an MCP client, selects the credential kind and operation class.
Both current operations require an `asc_api` credential and the `read` class.
A lease carries its immutable profile ID, kind, and a defensively copied app
scope. Profile IDs are opaque but must be non-empty printable ASCII values of
at most 128 bytes, so they are safe for audit and usage attribution. The server
records the profile ID only after resolution succeeds.

## App scope

`apps.view` rejects an app outside the resolved scope before constructing an
Apple client. `apps.list` rejects a lease with neither `AllowAllApps` nor an
allowed app ID, then sends the reviewed `filter[id]` query from
`GET /v1/apps` in the offline OpenAPI snapshot. Results are filtered again.
Scoped cursors must retain a subset-only `filter[id]`; otherwise the server
fails before making the next Apple request. This prevents a stale or hostile
cursor from widening an app scope.

The bounded scope supports at most the existing 50 filter values. A profile
that needs unrestricted access sets `AllowAllApps`; a larger discrete scope is
rejected rather than issuing an oversized or ambiguous provider query.

Credential key IDs, issuer IDs, and scoped app IDs use the same canonical
stable-identifier form: ASCII letters, digits, `_`, `-`, and `.` only. This
rejects control characters and query delimiters before values reach audit,
provider queries, or JWT construction.

## Credential probe

`ProbeCredential(ctx, material)` is a public fixed validation call for an ASC
API credential. It accepts a bounded, single P-256 ECDSA PEM and performs one
`GET /v1/apps?limit=1` through the same response-capped client used by MCP.
The probe disables retries, clears the supplied PEM bytes before returning,
and exposes only classified probe errors. It never returns a provider response
body or raw provider error.

## Tests and alternatives

Tests first cover server-selected metadata, scope denial before I/O, scoped
list filtering and cursors, profile audit attribution, probe error redaction,
one request, response limits, and PEM cleanup.

Filtering only after an unrestricted list would expose provider pagination and
does not enforce scope before the Apple call. Accepting raw credential options
or app IDs from MCP would let a client select authority, so the server derives
both from fixed operation descriptors instead.
