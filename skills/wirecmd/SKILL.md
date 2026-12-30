---
name: wirecmd
description: Use Wirecmd to discover and call local or remote MCP tools, query LSP for code navigation, run configured commands, and pipe structured results through jq. Use focused help for tool schemas and arguments, OAuth for supported remote servers, and age or environment secret references for configured credentials.
---

# Wirecmd

## Choose a route

Use Wirecmd for providers and tools available only through its configuration
or when you need shell pipelines such as filtering structured results with
`jq`. Follow local routing preferences when choosing between equivalent
capabilities. For example, use host `git` and `gh` for operations they already
cover, and prefer the harness's native browser tools for browsing an active
session. Use configured browser automation when the task needs its capabilities.

## Command output

Use Wirecmd as a shell-native capability interface. Keep client flags before
the server and tool names. Structured results default to compact JSON in pipes. Terminals default to
readable discovery/administration/errors and indented JSON tool results. Use
`--format json --color never` before positional names whenever machine output
is required, especially in a PTY. Send no assumptions about the upstream
protocol into a call.

`--format pretty` requests readable output without requiring a terminal.
`--color` (alias `--colour`) independently accepts `auto`, `always`, or `never`;
do not rely on a harness setting `NO_COLOR`. Successful help remains plain
text. Output choices do not disable OAuth: use `WIRECMD_NONINTERACTIVE=1`
separately when browser interaction is not permitted.

## Select configuration

Normal MCP and LSP calls need `wirecmd daemon run` in a persistent foreground terminal or
process session. Do not pass it --config; configuration is selected by each
caller. On Linux, XDG_RUNTIME_DIR must be absolute, private, and same-user;
macOS can use its validated per-user temporary directory when unset.
The daemon adopts changed configuration on subsequent calls, retaining
compatible instances. `wirecmd daemon reload` explicitly retires all sessions.
Use offline `wirecmd --help daemon`, `--help config`, or `--help auth` before
guessing administrative syntax. Do not replace a user's daemon without approval.

When `--config` is omitted, Wirecmd loads the global KDL file at
an absolute `$XDG_CONFIG_HOME/wirecmd/config.kdl`, falling back to
`~/.config/wirecmd/config.kdl`, then composes trusted workspace
`.wirecmd/config.kdl` files from the trusted root to the current directory.
Repeated `--config PATH` options replace discovery completely and preserve
their weakest-to-strongest order; explicit files can use any filename.

Workspace calls use one canonical project root. An explicit applicable `root`
wins; otherwise Wirecmd chooses the deeper of the nearest `.wirecmd/config.kdl`
directory and the Git worktree, then falls back to the trusted boundary or
caller CWD. A stronger `git-root #false` KDL 2 setting disables Git probing.
Use this resolved root when reasoning about `workspace` MCP child CWD, LSP
selectors and initialization, and daemon reuse.

MCP and LSP definitions omit `scope` for `workspace`, or may set
`scope "global"`. Scope chooses lifecycle ownership and a default provider
root, not where configuration is declared. Global stdio MCP and LSP providers
run from `$XDG_CONFIG_HOME/wirecmd` (or `~/.config/wirecmd`) and return
`global_root_unavailable` if that directory is absent. Context-free global HTTP
providers do not require it and can reuse across projects. Global LSP selectors
and initialization stay rooted there, never in an arbitrary caller project.

Provider-consumed strings may opt into call context with `(template)` and
exactly `${wirecmd.cwd}`, `${wirecmd.project-root}`, or
`${wirecmd.global-root}`. `$$` emits a literal dollar and expansion is
single-pass. Use templates only for MCP/LSP stdio executable, arguments, and
environment, or HTTP/SSE and OAuth values; do not suggest them for names,
scope, roots, selectors, implementation metadata, or age identities. A
context-dependent global provider may correctly use separate retained
instances when materialized startup values differ.

Manage trust explicitly when a workspace is not yet approved:

```sh
wirecmd config trust [PATH]
wirecmd config untrust [PATH]
wirecmd config trust status [PATH]
wirecmd config trust list
```

The optional path defaults to the current directory. A missing approval is the
recoverable `workspace_untrusted` error (exit 8); no discovered source is
`config_not_found` (exit 3). These commands remain non-interactive. A server
named `config` can still be called through `wirecmd mcp config`.

When asked to configure Wirecmd, use the [configuration reference](../../docs/configuration.md)
and the upstream provider's documented transport, executable, arguments and
authentication requirements. Choose global or project configuration according
to the requested reuse and overrides. Add an optional literal `description`
to MCP, LSP and exec providers to clarify their purpose. An MCP provider can
also define `tool "EXACT_TOOL_NAME" { description "..."; }` to curate tool
metadata. These descriptions do not alter the live schema or invocation.
Check the configuration with `wirecmd --direct mcp` before attempting a live
MCP call. Use live focused help or the lossless JSON call path when upstream
usage instructions assume native MCP registration or different argument syntax.

Manage generated capability guidance with `wirecmd --help skill`. Global
skills advertise global definitions; project skills use the effective trusted
configuration at the installation directory. If authorized to update a managed
skill manually, use `wirecmd skill regenerate
global` or `wirecmd skill regenerate project` from the appropriate directory,
with the same optional skills directory argument used for installation. Successful
installations are registered for automatic offline regeneration while the daemon
runs. Inspect
status before attempting to overwrite a modified or independently managed skill.
When authorized to acquire tool metadata, use `wirecmd skill refresh global`
or `wirecmd skill refresh project` (optionally with a configured MCP server
name). Subsequent complete discovery updates enabled historical inventories.
Registered guidance is reconciled automatically. Verify current tools and
schemas with live discovery. Use `wirecmd skill forget` for the relevant scope
to explicitly remove and disable observation capture for selected providers.

For selection guidance, set `skill-selection-hint` under `wirecmd`. Give each
provider its own `description`. For an individual MCP tool, add
`tool "EXACT_UPSTREAM_NAME" { description "What this tool does"; }` inside the
provider block. Use `wirecmd mcp SERVER` to find the exact name. The generated
description can show the hint, provider purposes, and qualified tool names
within its character budget. The body lists the tool descriptions. See
[capability descriptions](../../docs/configuration.md#capability-descriptions).

If a provider ships no skill, you can author a local package. Put a
`SKILL.md` with its own name and description in the package directory and add
`skill "provider-guide" { local "skills/provider-guide"; }` inside the provider
block. The path is relative to the declaring config file. When authorized,
publish it with `wirecmd skill sync project -- provider-guide` from the trusted
workspace, or use `global` for a global association. A harness can discover
the published package as a separate skill.

For configured skill packages, inspect `wirecmd skill status`
for the selected scope, and use `wirecmd skill sync` when authorized to acquire
configured packages. Command sources require explicit `-- NAME` selection and
run trusted installers in disposable staging without filesystem confinement.
Registered guidance is reconciled after acquisition. Refer to
[associated skills](../../docs/plans/associated-skills-plan.md) for configuration.
Use live Wirecmd schemas to translate upstream examples, including raw JSON
arguments. Compatibility may be unverified; avoid using known mismatched guidance.

## Use native LSP navigation and inspection

LSP navigation is a native capability rather than an MCP tool. Begin with
offline help:

```sh
wirecmd --help lsp
wirecmd --help lsp definition
```

The effective KDL configuration supplies one or more `lsp` blocks. Wirecmd
never selects or constructs a language server. The workspace config supplies
the executable, arguments, environment, and selector language IDs:

```kdl
lsp "primary" {
    implementation-id "optional-stable-metadata"
    selector language-id="your-language-id"
    initialization-options (template)#"{"root":"${wirecmd.project-root}"}"#
    stdio "your-language-server" {
        arg "--server-specific-option"
    }
}
```

`initialization-options` is one arbitrary strict JSON value. Omission sends no
member; explicit JSON `null` is sent. With `(template)`, only JSON string values
expand the three Wirecmd context references. Do not place secrets in the JSON,
expect object-key expansion or deep merge, or expect the document in status.

Selectors optionally accept a provider-root-relative `pattern`, defaulting to
`**/*`. Matching definitions are queried concurrently and their locations are
attributed to the provider. Query a saved UTF-8 file with one-based coordinates:

```sh
wirecmd lsp definition --file ./main.go --line 21 --column 13
wirecmd lsp references --file ./main.go --line 21 --column 13
wirecmd lsp hover --file ./main.go --line 21 --column 13
wirecmd lsp signature-help --file ./main.go --line 21 --column 13
wirecmd lsp document-symbols --file ./main.go
wirecmd lsp diagnostics --file ./main.go
wirecmd lsp workspace-symbols --query 'Wirecmd'
wirecmd lsp status --file ./main.go
```

Available operations are `definition`, `declaration`, `type-definition`,
`implementation`, and `references`; references exclude declarations unless
`--include-declaration` is supplied. Read-only inspection also provides
`hover`, `signature-help`, `document-symbols`, `diagnostics`, and `workspace-symbols`. Hover preserves ordered
plaintext, Markdown, and code blocks. Signature help preserves provider-attributed
callable labels, active states, optional plaintext/Markdown documentation, and
parameter labels resolved from validated UTF-16 offsets. Document symbols preserve nested
children; workspace symbols pass the explicit query unchanged to all
configured providers, including an empty query, without local ranking or
truncation. Normal calls retain selected sessions through the daemon; use
`--direct` only for one-shot diagnosis. Navigation results are normalized file
locations with one-based ranges, while inspection uses its own hover,
signature, or symbol collections and matching per-provider counts. Partial
provider failures are reported in structured provider
outcomes without noisy client stderr. Use `lsp status` to inspect configured
selectors and already-observed runtime identity and capabilities without
starting a process. `lsp_not_configured` and `lsp_no_matching_provider` mean
configuration or selector routing needs attention. `lsp_capability_unavailable`
means no matching server supports the operation; `lsp_encoding_unsupported`
requires UTF-16 support.

The bare `lsp` form is native help. A configured MCP server named `lsp` remains
callable through `wirecmd mcp lsp`. Do not assume any language/server catalog,
unsaved-buffer support, mutating operations, or dynamic completion.

## Configure HTTP values

See the [configuration reference](../../docs/configuration.md) for complete KDL
documents, discovery, composition, secrets, every transport, and LSP selectors.

Legacy HTTP+SSE uses `sse "URL"` instead of
`http "URL"`, with the same query/header value syntax below. Choose it only
for an explicitly configured legacy SSE endpoint; there is no transport
autodetection. SSE accepts static authentication headers but has no transparent
OAuth or auth-management commands. Do not suggest an SSE `oauth` block.
Transport switches replace the prior transport and its credentials rather
than inheriting them. See the [SSE milestone](../../docs/plans/sse-plan.md).

Streamable HTTP endpoints can declare structural query and header values:

```kdl
http "https://example.test/mcp" {
    query tenant="acme"
    query token=(secret)"age://API_TOKEN"
    header X-API-Key=(secret)"age://API_KEY"
    header Authorization=(secret)"env://AUTHORIZATION"
}
```

Unannotated values are literals. Context templates use `(template)` and the
three fixed references documented above. Secret references use either
`(secret)"env://NAME"` or `(secret)"age://NAME"`. `env` reads the invoking
CLI environment; `age` reads the configured encrypted store only when the
selected server executes. Query names are case-sensitive; header names are
case-insensitive. A stronger source replaces a matching key without moving it
and appends new keys. Existing endpoint query parameters are preserved unless a
structural query entry has the same key. The `Authorization` value is complete,
for example `Bearer ...`. Dynamic per-request headers are not part of this
slice. HTTP and MCP transport-owned headers are reserved and
rejected; see the [HTTP values plan](../../docs/plans/http-values-plan.md) for the
complete list.

Listing, completion, and LSP status do no secret work. `workspace` age
references search trusted workspace stores before the global store; `global`
references use only the global store. In daemon mode, resolved startup
credentials distinguish retained instances, so one server definition cannot
reuse an instance started with different credentials. See [age
secrets](../../docs/plans/age-secrets-plan.md) for encrypted-store discovery,
hardware prompts, and the threat boundary.

## Authenticate protected HTTP servers

When a Streamable HTTP (`http`) server has no configured `Authorization` header, Wirecmd can use
the official SDK's OAuth implementation. Dynamic client registration is
automatic. Configure a preregistered client only when the provider requires
one:

```kdl
http "https://example.test/mcp" {
    oauth {
        client-id "wirecmd-client"
        client-secret (secret)"age://OAUTH_CLIENT_SECRET"
        redirect-uri "http://127.0.0.1:8765/callback"
    }
}
```

The client ID and exact loopback redirect URI are required in the `oauth`
block; the client secret is optional. A static `Authorization` header disables
OAuth and cannot be combined with that block.

Manage local credentials with:

```sh
wirecmd auth login SERVER
wirecmd auth status SERVER
wirecmd auth logout SERVER
```

Normal MCP calls and auth administration use the daemon. Use `--direct` only
for deliberate one-shot testing or diagnosis. `status` is local-only;
`logout` removes Wirecmd's local credential and retires matching daemon
sessions. OAuth URLs and browser diagnostics go to stderr, never stdout.

When stdin and stderr are TTYs, an ordinary protected call may open a browser
and wait for authorization. Set `WIRECMD_NONINTERACTIVE=1` for scripts, CI,
and other callers that must receive `authorization_required` instead. This does
not suppress local hardware authorization needed by a selected `age://` value.
Explicit login also requires a local interactive terminal.

Wirecmd stores encrypted OAuth state using a random master key held by the
native keyring through `go-keyring`; there is no plaintext fallback. The MCP
SDK owns OAuth discovery, PKCE, registration, token exchange, refresh, issuer
validation, and retry behavior. Wirecmd owns only persistence, daemon
coordination, redaction, and shell error mapping.

## Discover before calling

Start by listing configured servers, then list the selected server's tools.
Request focused help for a tool before guessing its input shape:

```sh
wirecmd mcp
wirecmd mcp SERVER
wirecmd --help mcp SERVER tool TOOL
wirecmd mcp SERVER tool TOOL --help
```

MCP resources are separate from tools:

```sh
wirecmd mcp SERVER resources
wirecmd mcp SERVER resource-templates
wirecmd mcp SERVER resource URI
```

Lists are deterministic. Resource reads preserve upstream content order, using
text directly and base64 for blobs. Do not supply tool JSON or projected flags
to these operations.

Use `--config PATH` in these forms when an explicit source list is required.
Servers named daemon/config/auth/lsp remain reachable through `wirecmd mcp
SERVER`. The tool-side separator remains the raw argument overlay.

`wirecmd mcp SERVER --help` is equivalent to server help. For a configured
server literally named `--help` or `-h`, use `wirecmd mcp -- --help` or
`wirecmd mcp -- -h`; focused help uses the corresponding prefix form. MCP server and tool help
requires live metadata, so start the daemon or use `--direct` for a deliberate
one-shot request; it cannot fall back while the daemon is offline. Native and
administrative commands accept a final `--help` or `-h`. After `mcp SERVER tool TOOL`, a
final help flag uses the live schema: an explicit projected `help` property
receives it; otherwise Wirecmd renders tool help.

The distinct prefix form `wirecmd --help mcp --` inspects a configured server
literally named `--`; it is not shorthand for the `--help` alias escape.

Focused help is readable text. It identifies simple projected flags, the
original JSON names and types, and properties that need JSON input or a
fallback path.

## Choose the smallest clear call form

Use projected flags for straightforward top-level values:

```sh
wirecmd --config PATH mcp SERVER tool TOOL --query 'text' --limit 10 --enabled
```

For a named complex value, pass one JSON value to its documented flag:

```sh
wirecmd --config PATH mcp SERVER tool TOOL --filters '{"status":["open"]}'
```

Use `--` followed by exactly one JSON object to add properties that cannot be
projected uniquely, such as name-normalization collisions. Do not repeat a key
already supplied by a projected flag:

```sh
wirecmd --config PATH mcp SERVER tool TOOL --query 'text' -- '{"toolName":"value"}'
```

When the full object is clearer, use a lossless JSON path instead:

```sh
wirecmd --config PATH --json '{"query":"text"}' mcp SERVER tool TOOL
printf '%s\n' '{"query":"text"}' | wirecmd --config PATH --stdin mcp SERVER tool TOOL
wirecmd --config PATH mcp SERVER '{"tool":"TOOL","arguments":{"query":"text"}}'
```

## Run configured local commands

Start with `wirecmd --help exec`. Run a known profile with `wirecmd exec NAME`.
The profile supplies fixed arguments and environment overrides. Use
`(secret)"env://NAME"` or `(secret)"age://NAME"` in configured environment
values. Pipe input through stdin when needed. Exec runs locally as the
invoking account, streams the child's stdout and stderr with configured
secrets masked, and returns its exit status on normal completion.

## Compose and recover

Pipe ordinary JSON results through standard shell tools when it makes the next
step clearer. Calls are non-interactive unless both stdin and stderr are TTYs
and `WIRECMD_NONINTERACTIVE` is not `1`; in that interactive case protected
HTTP calls may open a browser for OAuth. A selected hardware-backed `age://`
value may separately request local authorization. Inspect the structured error
envelope and exit status when one fails; its category, code, and action
indicate whether to correct invocation, configuration, authentication,
transport, or an upstream tool failure.

Normal calls require the local daemon. Use `--direct` only for deliberate
one-shot testing or diagnostics; it does not retain server state between
invocations. See the [OAuth plan](../../docs/plans/oauth-plan.md) for the accepted
credential and provider-qualification boundary.
