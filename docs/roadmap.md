# Current Roadmap

Status: authoritative current-state handoff after v0.9.0; later items remain a
decision queue

## Purpose

This document gives a fresh contributor the current sequence, rationale, and
decision boundaries without requiring conversational history. Detailed feature
contracts remain in their linked authoritative plans. Items below preserve the
order in which open areas should be discussed; they do not authorize an
unspecified design or commit the project to every candidate.

The governing documents are the [product thesis](product-thesis.md),
[LSP plan](plans/lsp-plan.md), [MCP compatibility plan](plans/compatibility-plan.md),
[MCP resources plan](plans/resources-plan.md),
[age secrets plan](plans/age-secrets-plan.md),
[scope and invocation context plan](plans/scope-context-plan.md),
[context templates and LSP initialization options plan](plans/context-templates-plan.md),
[release-readiness contract](release-readiness.md), and
[macOS qualification plan](plans/macos-plan.md). The
[documentation index](README.md) routes contributors to authoritative milestone
documents and non-authoritative working material.

## Current baseline

Wirecmd v0.9.0 is the current stable release. Wirecmd is a shell-native
capability client and local daemon. MCP is its first upstream adapter rather
than the harness-facing abstraction. The baseline surface includes:

- explicit `wirecmd mcp` discovery, focused help, projected and exact-JSON tool
  calls, and deterministic structured results;
- stdio, Streamable HTTP, and legacy HTTP+SSE MCP through the official Go SDK,
  including transparent Streamable HTTP OAuth and encrypted credential
  persistence;
- composed KDL configuration with workspace and global provider scopes,
  canonical project-root resolution, trusted workspace discovery, retained
  sessions, terminal-aware output, and Fish completion;
- MCP resource and resource-template discovery plus resource reads; and
- selector-routed native LSP navigation, hover, signature help, document
  symbols, and workspace symbols across multiple providers, including strict
  arbitrary JSON initialization options.

Provider-consumed values may explicitly materialize canonical caller CWD,
project root, and global Wirecmd root through context templates.

Modern and legacy initialized stdio and Streamable HTTP are qualified. Legacy
HTTP+SSE is qualified with the official Go SDK, using its protocol revision
selection. Transparent OAuth for legacy HTTP+SSE remains deferred. The Go SDK
v1.9.1 legacy SSE transport still exposes a custom HTTP client as its extension
point, while Streamable HTTP has an SDK OAuth handler.

Normal operations remain daemon-backed and must fail clearly when the daemon is
offline. `--direct` is the explicit one-shot path. SDK protocol types and MCP
revision details must not leak into the public semantic command/result contract.

## Implemented v0.4.0 milestone

Age-backed secret resolution adds the fixed `age` CLI as an optional internal
provider beside `env`. It reads encrypted stores only for selected operations,
supports user-managed TPM and Secure Enclave identities, and keeps only
metadata needed to reuse retained daemon instances. Workspace discovery uses
`.wirecmd/config.kdl` and `.wirecmd/secrets.json.age`; the former top-level
workspace filename is not part of discovery. The exact contract and
qualification requirements are in the [age secrets plan](plans/age-secrets-plan.md).

## Implemented v0.5.0 milestone

The scope and invocation-context milestone lets MCP and LSP definitions use
`scope "global"` as well as the default `workspace` scope. Global lifecycle
ownership, provider roots, retained identity, LSP status, and age resolution
are scope-separated. Its complete contract and qualification matrix are in the
[scope and invocation context plan](plans/scope-context-plan.md).

Explicit context templates and arbitrary LSP initialization JSON build on that
scope resolution. Provider inputs may opt into canonical caller CWD,
project-root, and global-root values, and LSP definitions may pass one strict
JSON initialization value with expansion limited to its string values. The
complete contract is in the [context templates plan](plans/context-templates-plan.md).

## Implemented v0.6.0 milestone

Document pull diagnostics uses the advertised LSP capability and existing
initialization options. The [LSP plan](plans/lsp-plan.md) defines synchronization,
provider outcomes, and the report contract.

## Implemented v0.7.0 milestone

Configured commands now support one-shot local execution with environment
secret injection. Brokered execution, per-command execution defaults, and
additional delivery mechanisms remain research topics in the
[configured command note](notes/exec-secrets-proposal.md).

## Implemented v0.8.0 milestone

This milestone adds configuration-aware agent skills, proactive tool
inventories and associated provider skill management. The six slices,
[capability descriptions](plans/capability-descriptions-plan.md),
[managed skill generation](plans/managed-skill-generation-plan.md),
[observed MCP tool inventories](plans/observed-inventories-plan.md),
[associated provider skills](plans/associated-skills-plan.md),
[command-based skill acquisition](plans/command-skill-acquisition-plan.md), and
[automatic synchronization](plans/automatic-managed-skills-plan.md) are
implemented. The
[managed skills proposal](notes/managed-skills-proposal.md) records the
incremental delivery direction and decisions still needing qualification.
The README and public positioning review is incorporated in this release.

## Implemented v0.9.0 milestone

Generated skills preserve general selection guidance and prioritize provider
purposes and tool names in the description. An optional
[selection hint](configuration.md#skill-selection-hint) adds environment
routing guidance, and `LOCAL.md` carries detailed instructions. Managed
provider skills direct callers to Wirecmd for live argument discovery.

## Decision queue

### 1. Later LSP edit operations

Rename, code actions, and other edit-oriented operations need a separate
decision about preview, conflicts, filesystem writes, and the shell contract
for edits returned by the server.

### 2. Candidate additional MCP primitives

Evaluate prompts, subscriptions, Tasks, sampling, and richer elicitation by
concrete shell/agent value. Do not pursue protocol breadth or competitor parity
as goals by themselves. Prefer official SDK APIs and preserve the existing
semantic boundary; bring any confirmed SDK gap back for deliberation before a
shim or dependency change.

### 3. Candidate MCP-server frontend

One future exploration is exposing Wirecmd's normalized daemon capabilities as
a latest-revision MCP server. Before accepting that slice, deliberate whether
and how configuration filters exposure by upstream server, tool, resource,
prompt, and native capability; its defaults, inheritance, and fail-closed
behavior are intentionally undecided. A frontend should reuse existing daemon
semantics and could eventually front native LSP operations or translate
supported older upstream MCPs, but it must not drive a generic proxy framework
or weaken the shell-first product boundary.

## Open qualification

Physical Apple Silicon qualification of Secure Enclave-backed age resolution
remains open. Run the [release checklist](release-readiness.md) on the tagged
build with a non-secret sentinel, independently of any upstream service.

## Deferred supporting work

Persistent MCP metadata was deliberately removed from the current help and
completion contract. Dynamic tool/argument completion may reconsider a cache
that survives daemon restarts and refreshes on reload only through a new
accepted contract. Bash/Zsh completion, service-manager integration, binary
archives, package-manager distribution, Windows support, advanced OAuth modes,
language-server catalogs, unsaved editor buffers, and file watching remain
deferred unless promoted through a separate plan. Arbitrary secret-provider
commands, provider plugins, secret-file templating, and inherited-environment
hardening are also deferred.

## Working rule

Before implementing each numbered area, inspect current code and upstream
versions, write the smallest coherent plan, and identify public-contract,
configuration, dependency, lifecycle, or security decisions for user review.
Resolvable implementation details do not require escalation. If evidence would
change the accepted direction, explain how and why and ask before substituting
an alternative. A new user-facing configuration format or dependency change
requires explicit approval. Commits, pushes, merges, tags, releases, and other
external publication remain separately authorized actions.
