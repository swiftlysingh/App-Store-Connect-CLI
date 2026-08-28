# Hosted command policy sidecar

`cmd/asc-manifest` owns the deterministic command inventory. It records what
the materialized CLI tree proves. `internal/hostpolicy` turns that inventory
into a hosted-policy document, but it never treats a command name, help text,
family, or exact-rule proposal as an authorization decision.

The checked-in `manifests/asc-4.10.0.hosted-policy.reviewed.json` file is the
only authority for an executable command or flag review. It contains complete,
exact-ID descriptors. Its schema version, source lock, and command-inventory
digest must match before the generator merges it. The merge keeps CLI paths,
flags, defaults, lifecycle facts, aliases, and compiler-owned host input
metadata from the inventory. An overlay cannot create a key, replace a
non-executable node, or alter source facts.

The generated `manifests/asc-4.10.0.hosted-policy.json` is deterministic. It
contains every command and flag even when pending, so inventory drift is
visible without granting execution. The 51 non-executable command nodes are
reviewed as `group_only` with credential and executor `none`. The exact
`apps.list`, `apps.view`, and `builds.list` R0 descriptors are also reviewed for
their typed MCP adapters; 1,790 executable commands and all 8,963 raw CLI flags
remain pending.

Family and exact tables are planning proposals only. They may suggest a
category in the generated artifact, but their status stays `needs_review` and
the execution loader rejects them. Add a complete exact overlay descriptor
when the review is done.

## Alias evidence

The inventory records aliases only when command factories declare them through
source metadata. Command metadata distinguishes executable operation aliases
from command-subtree aliases. The `BindDeprecated*FlagAlias` helpers record the
exact canonical flag, including when a command factory clones a flag set. No
alias is parsed from help text, replacement prose, a name, or flag usage.

The policy generator copies every source alias and compares it with the
inventory during validation. Review overlays cannot directly review operation
or flag aliases. Once the canonical target is reviewed, their security fields
are derived from that target and validation requires exact equality. Subtree
aliases remain independently reviewed because they are command groups, not a
second executable spelling. Both inventory and policy validators reject
self-references, unknown targets, and cycles without recursive traversal.

## Execution boundary and CI

`LoadForExecution` accepts only canonical JSON bytes. It rejects duplicate
keys, case variants, unknown fields, whitespace or ordering drift, and
trailing JSON before strict full-coverage validation. The loader requires an
exact reviewed descriptor for every command and flag.

`make check-hosted-policy` is the current CI gate. It checks source lock,
inventory coverage, overlay validity, deterministic generated output, source
aliases, and policy structure. It does not claim completeness. `make
check-hosted-policy-complete` runs the strict execution gate and is expected to
fail until the pending count reaches zero. CI must not add that target until
the reviewed overlay is complete.
