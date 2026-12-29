# Capability discovery and managed skills

Status: draft, non-authoritative. The direction and incremental delivery are
agreed. Slice 1 has an [accepted configuration contract](../plans/capability-descriptions-plan.md).
Slice 2 has an [accepted generation contract](../plans/managed-skill-generation-plan.md).
Slice 3 has an [accepted observation contract](../plans/observed-inventories-plan.md).
Subsequent slices need their own accepted contracts before implementation.

## Purpose

An agent should recognize when a configured Wirecmd capability can help and
select an appropriate tool with as little exploratory work as practical.
Configuration should supply reusable knowledge across agent harnesses and
reduce the need for agents to maintain their own discovery notes.

This evolves the [product thesis](../product-thesis.md)'s discovery principle
toward progressive disclosure. Proactively expose useful capability inventories
while retaining focused, live inspection for exact schemas and execution.
Measure success by reliable tool selection and total context and discovery cost.

## Discovery model

| Surface | Knowledge |
| --- | --- |
| Skill name and description | Provider names, purpose, recognizable tool names where space permits |
| Skill body | Tool inventory, concise descriptions, invocation conventions, guidance references |
| Associated provider skills | Domain knowledge, workflows, examples and supporting resources |
| Wirecmd CLI | Live tool lists, schemas, operation help, current runtime state and invocation |

Tool names alone can communicate substantial information. Preserve exact names
and include concise descriptions where useful, particularly for ambiguous or
provider-specific operations. A missing description does not hide a tool.
Avoid arbitrary inventory limits that silently remove capabilities. Detailed
schemas and lengthy guidance can be loaded on demand.

Provider-authored skills may assume native MCP registration or their own CLI.
Generated guidance should explain the corresponding Wirecmd invocation path.
Keep the upstream skill package and its relative resources intact where possible.
Allow explicitly configured supplementary instructions or adaptations when needed.
In particular, explain how to translate upstream MCP arguments into Wirecmd's
lossless raw JSON call and how to inspect projected flags. Preserve provider
workflow advice while correcting incompatible invocation examples. Give agents
enough guidance to configure Wirecmd themselves when authorized, including
where to find configuration documentation and how to add or correct descriptions.

## Delivery slices

### 1. Configuration metadata

Introduce optional provider descriptions for MCP, LSP and exec, with optional
MCP tool descriptions keyed by exact upstream tool name. Configuration-supplied
descriptions take precedence over upstream descriptions. Existing configurations
remain valid. Descriptions compose with provenance using the existing source
model, including an explicit way to clear inherited metadata.

The first slice establishes the configuration contract and composition. Generated
discovery consumes it in the following slice; changes to existing CLI discovery
output can be considered alongside that consumer. Description-only changes
should not change retained-instance identity or retire processes or connections.
Tool metadata is descriptive; it does not grant, filter, rename or establish
live upstream capabilities.

Acceptance: composed descriptions are deterministic, static discovery requires
no provider connection or secret resolution, and description edits preserve
equivalent retained sessions.

### 2. Managed skill generation

Generate a skill from the installed Wirecmd version and effective trusted
configuration. Embed or otherwise distribute the bundled base instructions
with the binary so a repository checkout is unnecessary. Include configured
provider descriptions, declared tool metadata, LSP operations/selectors and
exec profiles. Mark the distinction between declared and observed tools.

Support explicit installation, regeneration and status inspection. Install
only into selected harness destinations and track Wirecmd-owned files. Reject
collisions with unrelated skills unless the user deliberately adopts or
replaces them. Keep generated output deterministic and update it atomically.

Start with a single generated `wirecmd` skill, supported by independently
installed provider-authored skills. Revisit provider-specific generated skills
if actual agent trials expose selection or inventory-size problems.
Use the distinct `wirecmd-project` name for project installations, anchored to
the selected directory. Embed the base instructions and link detailed reference
documentation to the installed version or corresponding source revision where
available.
The [Agent Skills specification](https://agentskills.io/specification) limits
descriptions to 1,024 characters. Recent [Codex CLI documentation](https://learn.chatgpt.com/docs/build-skills#skill-descriptions-in-codex-cli)
describes omission of descriptions by default from 0.176.0 onward and an
option to restore them. [Claude Code](https://code.claude.com/docs/en/skills)
uses a description context budget. Qualify actual harness versions, target
directories, duplicate-name behavior and refresh semantics before settling the
default layout. Shared `.agents/skills` and native harness paths are candidates.

Acceptance: a configured capability can be selected in a real agent session;
generation works offline and does not change unrelated harness configuration.

### 3. Observed tool inventories

Persist compact MCP tool summaries from successful discovery and regenerate
the corresponding skills. Reuse the sorted, redacted catalog already produced
by `sessionToolCatalog` in `internal/cli/cli.go`. Retain exact names, titles and
useful descriptions, with observation time and sufficient identity information.
Full schemas remain live, on-demand metadata.

Provide deliberate refresh for selected providers or an effective context.
This may start a process, connect to a remote server or require applicable
authentication. Ordinary offline generation and completion remain free of
these effects. Successful ordinary tool discovery can update the inventory
without an additional upstream list request.

This is a new consumer for persistent metadata. The previous tool cache was
withdrawn in the [live help plan](../plans/help-metadata-plan.md); offline help
and completion are separate decisions. Keep actual invocation and focused help
authoritative against live metadata.

An inventory must be associated with the effective configuration, relevant
context and authentication identity that produced it. A global configuration
declaration alone does not establish a globally reusable inventory. Mark stale
or unavailable observations honestly; do not silently substitute one account's
or workspace's tools for another's. Resolve the tradeoff between offline
generation and credentials whose current identity cannot be checked offline.

Current retained-instance authentication keys are daemon-local HMACs. They
cannot correlate observations across restarts or direct clients. Environment
values may change, age stores may rotate, OAuth credentials require runtime
keyring access, and even a stdio provider without explicit credential fields
can inherit authentication from its environment. A durable keyed fingerprint
would therefore still be insufficient to establish the current upstream
principal without sensitive runtime work. Before implementing persistence,
decide whether to publish clearly labelled last-observed inventories when
current authentication cannot be established, or only publish observations
whose identity can be established. Never borrow a project/account observation
for a global skill merely because provider names agree. Retention and disclosure
policy need an accepted contract.

#### Versions, revisions and observations

Treat the provider version, tool catalog revision and skill package version as
separate facts. The pinned MCP SDK exposes the server's reported implementation
version through `ClientSession.InitializeResult().ServerInfo.Version`. Its tool
model has no standard per-tool release-version field. Retain the reported
provider version (or unknown if unavailable) and a deterministic revision digest
of the redacted tool summaries separately. Do not equate server version with
MCP protocol revision or infer a tool version from the executable name.

| State | Inventory and skill behavior |
| --- | --- |
| Same installed/reported version, stored observation | Reuse the last successful applicable observation offline, labelled with its observed version and freshness. A lack of recent observation alone does not establish that it is obsolete. |
| Same version, freshly observed catalog | Compare the content revision, including names and descriptions. Replace the stored catalog on a complete successful observation, even if the version string is unchanged. Documentation-only corrections can be useful. |
| New provider version available, current provider still unchanged | Keep the current observed catalog and associated installed skill. Report the available update separately where a source can establish it. Do not describe the unpulled version as live. |
| New provider version actually observed | Use the newly observed catalog for that context. Reassess compatibility of any associated skill, retaining version provenance and explicit update policy. |
| Provider version unavailable or unverified | Preserve the distinction between historical metadata and current capability. Use content revision and observation time without inventing a version. |

Authentication and invocation context remain independent of version. Two
accounts using the same provider version may advertise distinct tool catalogs.
Conversely, an upstream service can revise capabilities or descriptions without
changing its reported version. A successful refresh of an identical catalog can
advance freshness metadata without republishing unchanged skill content solely
because a timestamp changed. A known context or account mismatch invalidates
applicability regardless of version. The policy for offline-unverifiable
identity remains the decision above.

#### Provider version intent and acquisition

Keep the desired version or reference, actual running version, observed catalog
revision, and available update distinct. A configurator may pin a provider via
its executable, launcher arguments, package version, deployment endpoint or
another upstream-specific mechanism. Tracking a claimed pin alone cannot make
an arbitrary executable or remote endpoint honor it. A floating reference
such as `latest` may resolve differently when launched again; the runtime
version is established by the actual provider observation, not the reference.
MCP server versions and optional LSP server versions are useful observations.
Exec commands and individual MCP tools may require explicitly configured
version information or an upstream-specific probe; there is no universal
version detection or update mechanism for these families. Version observation
must also follow the negotiated MCP protocol and SDK capabilities; for example,
the [2026-07-28 MCP changelog](https://modelcontextprotocol.io/specification/2026-07-28/changelog)
describes the removal of the initialize exchange. The reported version is
optional evidence for inventory compatibility regardless of the retrieval path.

The open ownership decision is whether Wirecmd should manage provider
acquisition and version resolution, or initially retain the existing contract
where the configured launcher or remote deployment controls that behavior and
Wirecmd observes the result. A generic explicit acquisition command could be
considered if real providers require it. Keep installer/package-manager-specific
semantics in configuration. A floating provider may re-resolve when it starts,
subject to its launcher and cache policy. The existing daemon starts providers
lazily, so a daemon restart or reload is not itself a provider update operation.
Changing that behavior would require an explicit lifecycle decision.

Existing launchers illustrate why version selection belongs to their own
configuration. [uv tool execution](https://docs.astral.sh/uv/concepts/tools/)
can reuse cached or locally installed versions; a floating `@latest` selector
has distinct refresh behavior. [npm's offline policy](https://docs.npmjs.com/cli/v11/using-npm/config/#offline)
distinguishes no-network execution from preferring cached data. A launcher
called with a floating selector does not establish offline availability or
the version actually executed. [npm publication](https://docs.npmjs.com/cli/v11/commands/npm-publish/)
also prohibits reuse of a published package name/version, so same-version
corrections are source-specific (for example mutable Git references or live
server catalog revisions), rather than a universal package update mechanism.

Reuse locally available compatible provider/skill artifacts and historical
inventories when the configured acquisition policy permits offline operation.
An unavailable source or failed refresh must not silently change a pin or imply
that another version is running. Distinguish provider availability, inventory
freshness, skill acquisition failure and compatibility status. A failed provider
refresh should be reported and skipped during a multi-provider refresh so other
providers can succeed. Configuration syntax, provenance and workspace trust
validation retain their existing contract; a failing upstream is distinct from
invalid effective configuration.

Wirecmd owns protocol-correct client behavior, lifecycle management and
actionable errors for each provider. Upstream availability, service health,
dependencies and provider implementation failures remain upstream concerns.
Unreachable endpoints, failed initialization, authorization requirements,
timeouts and incomplete tool listings must be handled independently. A failed
provider refresh leaves its last applicable observation as historical metadata
with the failure reported, or leaves only configured metadata if there is no
applicable observation. Never replace a complete catalog with a partial failed
listing. Healthy providers continue to refresh and execute, with their retained
instances unaffected. An explicitly requested call to a failing provider still
returns the relevant error and exit status; multi-provider acquisition or
refresh preserves successful results and exposes partial failures.

Acceptance: discovery survives a restart as useful skill metadata, identity
changes do not cross-disclose inventories, removed tools disappear after a
successful refresh, same-version catalog corrections are retained, and upstream
failures do not interrupt healthy providers or erase their usable observations.
Live help and invocation retain their contract.

#### Slice 3 decision record

- Historical disclosure. Persisting a private historical observation and
  publishing its tool names/descriptions in an agent-readable skill are
  separate effects. Labels communicate uncertainty but cannot prevent
  cross-account disclosure of metadata. The user accepted explicit context
  refresh as the authorization for subsequent historical publication. A known
  mismatch or different configuration context excludes the observation. Scope by exact
  configuration and context, with global-only and selected project anchors
  distinct. A version match alone is insufficient.
- Capture and publication. Accepted initial contract: explicitly refresh
  the managed inventory for the selected context and subsequently harvest
  complete successful ordinary discovery for applicable contexts. Persist
  observations separately from installation. Publish during explicit skill
  regeneration, leaving automatic regeneration and registration of custom
  installation destinations to slice 6. This avoids silently rewriting or
  finding unmanaged skill directories. Explicit-config invocations require a
  deliberate association before their observations can feed discovered skills.
- Replacement and retention. Prefer the latest complete successful observation
  per applicable context/provider identity, including a successful empty
  catalog, with no expiry merely due to age. Keep failure outcomes separate.
  Concurrent direct and daemon discovery must commit only the context that
  produced the result, prevent an older completion from replacing newer data,
  and preserve successful live discovery even if optional persistence fails.
  Explicit refresh reports partial upstream and persistence failures. Store
  observations privately with atomic replacement and an explicit cleanup
  affordance; broader version history can be considered when there is a consumer.

### 4. Associated external skills

See the [accepted associated skills contract](../plans/associated-skills-plan.md).

Allow one or more skills or guidance packages to be associated with a configured
provider. Support direct acquisition from a Git repository (including ref and
subdirectory), a local path, and suitable downloadable packages as justified by
real providers. Also support references to skills maintained independently.

Wirecmd owns managed installation, source and revision tracking, update and
removal of its own artifacts. Keep acquisition separate from publication into
harness skill directories. Preserve package-relative files and record the
provider association. Removing a reference should not delete independently
maintained files. Shared installations need explicit ownership semantics.

External skill updates are explicit by default; configurable automatic updates
remain an option. A skill version may need to match a provider version, tool
inventory or supported call conventions. Record both revisions where known,
allow pinning compatible versions, and investigate upstream compatibility
metadata. Do not equate the newest skill with a compatible skill automatically.

Track skill source identity, installed version when declared, resolved source
revision (for example a Git commit) and installed package content digest.
Distinguish the configured desired version or ref, the version and revision
actually acquired, and an optionally checked available version or revision.
An already installed same-version package remains useful offline. An explicit
refresh may retrieve a corrected same-version revision; a newer release that
has only been discovered does not supersede the installed package. A pinned
revision changes only through an authorized update. Provider version constraints
or an explicit user-maintained compatibility mapping may select the applicable
skill when upstream publishes no compatibility declaration. Changes to live
tool catalogs do not implicitly pull or install new skill packages.

#### Coordinating two acquisition paths

A provider and its associated skill may originate from different sources and
have independent version and update policies. A provider packaged with its
skill may yield both from one resolved artifact or revision; reuse that result
where possible. When a provider and skill source are independent and their
desired compatible revisions are known, acquisition may run concurrently.
When a provider tool supplies the skill, its source location or the applicable
revision, acquire or initialize the provider first and resolve the dependent
skill acquisition from that result. A remote MCP provider may expose a version
or skill artifact without offering any client-side control over its deployment.
For example, the [Context7 portable plugin](https://github.com/upstash/context7/blob/master/plugins/agent-plugins/context7/README.md)
packages a skill reference with configuration for a separately deployed MCP
endpoint. Acquiring the plugin does not establish the hosted deployment's
version or prove compatibility with the acquired skill revision.

Keep the successfully installed revision and the newly acquired candidate
distinct until acquisition succeeds and applicable compatibility can be assessed.
An update check, partial fetch or failed acquisition does not replace the
last-good compatible skill. If the running provider changes and an existing
skill is known to be incompatible, flag or withhold the incompatible guidance
according to the accepted compatibility policy. Avoid requiring unrelated
providers or their skills to succeed as a single transaction. Record partial
outcomes and allow retry of the affected provider or skill. This coordination
is specific to provider/skill acquisition, within Wirecmd's shell-native
lifecycle model.

The existing [skills CLI](https://github.com/vercel-labs/skills) is relevant prior
art for acquisition, target selection and revision locking. Evaluate reuse or
interoperability before adding a dependency or duplicating a general-purpose
skill manager. Wirecmd's specific value is tying capability configuration to
agent discovery and usage guidance.

Acceptance: a provider skill with supporting files can be installed from a
repository subdirectory, updated deliberately, and removed without affecting
unrelated skills or configuration. The agent can use it with Wirecmd.

### 5. Command-based and MCP-based acquisition

See the [accepted command acquisition contract](../plans/command-skill-acquisition-plan.md).
MCP-based acquisition remains deferred until a provider artifact contract is demonstrated.

Support non-interactive, explicitly configured acquisition commands for
providers whose skill distribution requires an installer. Reuse existing
execution and secret-delivery concepts where applicable. A command receives a
staging context and a declared way to supply inputs, and produces identifiable
skill artifacts. The configurator chooses command arguments, output paths and
environment settings according to the upstream installer.

The proposed execution contract describes executable and structured arguments,
working directory, environment, required filesystem inputs, expected output
destinations and applicable credentials. Use a disposable staging directory,
optionally a temporary home or configurable target paths. Import only the
declared skill artifacts after successful execution and validation, then publish
them through the same managed installation path as direct acquisition.

Some installers do considerably more than write skills. For example,
[Context7's setup implementation](https://github.com/upstash/context7/blob/master/packages/cli/src/setup/agents.ts)
defines a global Codex rule that appends to `~/.codex/AGENTS.md` alongside its
skill and MCP configuration destinations. Cooperating installers can often be
redirected through arguments, CWD or environment. Externally managed references
remain useful when staging is impractical or the user wants upstream to own
installation.

Temporary CWD and HOME are redirection mechanisms, not filesystem confinement.
An installer can use absolute paths or other account information. Keep the
execution contract compatible with future isolated launchers and collect
evidence from less-cooperative installers. Chroot, mount namespaces and tools
such as Bubblewrap are candidates for later investigation; platform support,
privileges, filesystem mappings, network and credential access need separate
consideration. No sandbox backend or dependency is selected here.

MCP acquisition can reuse the same artifact contract when a configured tool
returns skill contents, a retrievable artifact, or produces files in an agreed
local destination. A path on a remote server alone is insufficient to import
its files. Determine actual return formats from real providers before adding
an adapter. Automatic configuration synchronization must not implicitly run
arbitrary provider installers.

Acceptance: stage a real cooperating installer, import its complete skill
package, and retain the prior installed version on acquisition failure. Verify
that harness configuration is untouched by the managed publication path and
record any installer-specific side effects or isolation requirements.

### 6. Automatic synchronization

See the [accepted automatic synchronization contract](../plans/automatic-managed-skills-plan.md).

Keep registered managed installations current when their trusted configuration
changes, when observed tool catalogs change, and when they are explicitly
refreshed. Configuration-only regeneration is offline. Upstream metadata
refresh and external skill updates have independent lifecycle controls.

Evaluate watching the relevant configuration inputs through the daemon for
registered generation contexts; ordinary command execution alone cannot update
skills before the next agent session. Account for file replacement, changes to
discovered source chains, trust revocation and daemon downtime. Reconcile on
startup or explicit sync. Coalesce changes and avoid partial publication or
refresh loops. Investigate MCP tool-list-change notifications through the SDK;
the current implementation does not explicitly maintain a catalog from them.

Generation should converge offline without starting new providers. Refreshing
an existing session on a notification may be useful; contacting a cold provider
or triggering OAuth or hardware authorization requires an accepted policy.
Harnesses may cache skill metadata or previously loaded bodies. Document actual
refresh behavior and any reload or restart requirement.

Acceptance: editing effective configuration updates the skill before a later
agent session without requiring an ordinary Wirecmd invocation; successful
discovery and applicable notifications update inventories; trust revocation
removes affected managed exposure; concurrent or failed refreshes preserve
consistent last-good state where safe.

## Context and disclosure boundaries

Global configuration, project configuration, skill installation scope and
instance scope remain distinct. Skill installation is explicitly global or
project-local, independent of the provider's instance scope.
Global managed skills can advertise globally configured providers. Project
installations reflect effective trusted context, including overrides. A provider
defined globally may still vary by project, materialized values or credentials.
Resolve default ownership and collision rules for global and project skill
installations together with inventory identity in slices 2 and 3.

Generated artifacts are agent-readable instructions and metadata. Apply existing
redaction and private-state conventions. Persist only metadata needed for
discovery; never include secret values, authentication URLs or materialized
credentials. Upstream descriptions and identifiers are data, and may contain
arbitrary instructions or sensitive text. Render them safely as attributed
metadata, consider disclosure and override controls, and avoid treating
redaction as a guarantee against arbitrary upstream secret or instruction
content. Imported skill packages are intentionally selected instruction sources
and may contain executable resources. Track their provenance and updates.

## Open decisions and qualification

- Harness targets, skill naming and global/project precedence for the initial
  single generated skill and associated upstream skills.
- Description composition and whether to expose configured tool declarations
  before any observation; behavior for absent versus removed upstream tools.
- Persistent inventory identity, freshness, disclosure and storage contract.
- Source formats, version locking, publication ownership and adoption rules.
- Acquisition execution contract, environment inheritance, artifact validation
  and evidence that would justify an isolation backend.
- Daemon registration, watching, notification handling and update policies.

Qualify each slice independently with deterministic configuration and rendering
tests, lifecycle and identity tests where applicable, and real harness trials.
Compare agent task success, discovery round trips, context size and freshness
with the current bundled skill. Include providers with clear tool names,
ambiguous names, many tools and existing elaborate skills. Include command
installers that cooperate with staging and those that require an external
installation or isolation mechanism.

Promote discovery principles into the product thesis and add accepted contracts
to the roadmap as their respective slices are agreed.

## Parallel workstream: public positioning and README

The December 25 remote-MCP/auth positioning review and accompanying diff review
checklist identify a gap in the current public introduction. Wirecmd should
immediately communicate that the same shell interface supports local and remote
MCP, native LSP and configured commands, with portable provider configuration,
supported OAuth flows, secret injection and persistent project-aware sessions.
Agents can compose capabilities with ordinary Bash, Python and JSON tooling.
This documentation work can proceed independently of all six implementation
slices. Describe managed discovery and skill management as they become available.

### Deliverables

- Revise the README title or opening and Why section to establish the shell-first
  local and remote capability story. Name Streamable HTTP early, retain LSP,
  configured commands, project-aware sessions and shell composition, and make
  configuration and credentials outside the harness a visible benefit.
- Add an easy-to-find, verified remote Streamable HTTP configuration example,
  with supported OAuth or header/query secret references. Clearly identify
  illustrative endpoints and tool names. Signpost the remote example from the
  local first-call walkthrough.
- Check the bundled skill, documentation index, configuration reference and
  product thesis for materially incomplete positioning. Update affected surfaces
  according to their purpose. Suggest a short GitHub description and topics
  separately from repository edits.
- Keep the attached review's registry census as editorial context. Omit census
  figures from the README; an absent static authentication declaration does not
  establish that an endpoint is unauthenticated.

### Verification and acceptance

Verify each published claim against current implementation, configuration
documentation, pinned SDK behavior and tests. Specifically check stdio,
Streamable HTTP, legacy HTTP+SSE, supported OAuth discovery (including RFC 9728
where claimed), registration, refresh, protected HTTP flows, and environment-
and age-backed secret references in headers and query parameters. Narrow claims
to the evidence and record any capability gaps for later product decisions.
Preserve the trusted-configuration and secret-handling boundary, and distinguish
the proposed sandboxing work from current functionality. Future secret providers,
including 1Password, remain future work.

Acceptance: a reader scanning only the title, opening and Why section understands
shell-native local and remote MCP access, Streamable HTTP, LSP, configured
commands, project-aware continuity, OAuth and secrets outside the harness, and
ordinary shell composition. At least one verified remote configuration example
is easy to find. Run relevant documentation and capability tests, recording
exact commands, results, supporting files/tests, the chosen positioning line,
and any remaining capability or documentation gaps. Auth implementation changes
and external repository metadata updates require their own authorization.

### Local qualification of the positioning revision

The README now introduces local and remote MCP, Streamable HTTP, configured
commands and project-aware sessions alongside LSP and shell composition. The
remote example was extracted verbatim into a temporary KDL file and accepted
by `go run . --config PATH --direct mcp`, returning the configured `remote`
server with HTTP transport without resolving credentials.

The focused transport, OAuth and secret-delivery suite passed:

```sh
go test ./internal/cli -run 'Test(DirectStreamableHTTP|DirectLegacySSE|DaemonStreamableHTTP|DaemonLegacySSE|SDKOAuthDCR|OAuthFixture|SSESkipsOAuth|StaticAuthorization|AgeBatchFeedsHTTP)' -count=1
```

`TestSDKOAuthDCRPersistsAndReusesToken` covers hinted protected-resource
metadata discovery, registration with the SDK and successful refresh.
`TestOAuthFixtureOriginAndLegacyFallbackWithoutMetadataHint` covers fallback
when protected-resource metadata retrieval returns 404; it does not establish
universal discovery compatibility. `TestOAuthFixturePreregisteredClients` and
`TestOAuthFixtureProviderDenialAndRefreshFailureMapToAuthentication` cover
preregistered clients and failure handling. `TestSSESkipsOAuthAndRejectsAuthAdministration`
establishes the legacy transport's OAuth boundary. The README limits its claims
to supported Streamable HTTP OAuth flows. Independent Sol review found the
revised positioning and configuration example consistent with the brief.
