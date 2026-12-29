# Observed MCP tool inventories

Status: accepted third slice of managed capability discovery.

## Refresh and publication

```sh
wirecmd skill refresh global|project [SERVER]
wirecmd --direct skill refresh global|project [SERVER]
wirecmd skill status global|project [SKILLS_DIR]
wirecmd skill regenerate global|project [SKILLS_DIR]
wirecmd skill forget global|project [SERVER]
```

Refresh uses the same global-only or trusted project context as managed skill
generation. The global anchor is home, even when called from another project.
Project refresh uses the canonical current directory. Explicit refresh
authorizes historical inventory capture for the selected providers. A subsequent
complete successful ordinary MCP tool listing or server help updates an
already-enabled applicable inventory. Unassociated `--config` invocations and
internal HTTP schema priming do not authorize persistence. Installation, status and regeneration remain offline. Registered publication
is governed by the [automatic synchronization contract](automatic-managed-skills-plan.md).

Refresh uses the daemon unless `--direct` is explicit. A server argument selects
one provider with ordinary invocation interaction. Batch refresh attempts each
provider independently, with a two-minute deadline per provider and no
interactive browser authorization. Use `-- SERVER` for a hyphen-prefixed name.
Configured secret resolution retains its existing contract. Partial batch success
uses the existing multi-provider outcome convention (`ok: true`, `partial: true`,
individual outcomes); all failures return the first error and provider details.
A complete successful empty list replaces the observed inventory. Failed or
incomplete observations retain the last applicable complete observation.
`forget` removes selected current-context observations and disables capture,
reconciling registered guidance. Obsolete configuration
keys are not selected by this operation.

## Identity and historical disclosure

The installation anchor, source chain, selected provider's static execution
configuration and relevant root/secret configuration determine the applicability
key. Global and project observations remain separate regardless of provider
instance scope. Descriptive changes and unrelated provider edits do not change
this key. Live execution evidence can invalidate a previously observed materialized
context; offline generation does not probe Git or resolve credentials.

Explicit refresh authorizes historical publication in that context, including
when current authentication is unverified. Known comparable execution and
credential changes exclude the prior catalog. Comparable credential evidence
includes a daemon-local opaque identity within the same daemon lifetime and an
OAuth credential record's random generation. Explicit authentication changes
and detected OAuth generation replacements invalidate associated observations.
Identity can remain incomparable across daemon restarts or direct invocations,
including inherited environment credentials. No durable secret-derived auth
fingerprint or offline credential resolution is introduced to establish the
upstream principal. This is historical disclosure under user authorization,
with current identity and availability unverified. Separate direct invocations
do not establish comparable daemon-local proof for explicitly resolved env or
age credentials either.

Persist redacted names, titles and descriptions, the reported implementation
version when available, a tool catalog digest and observation/check times.
Same-version revisions replace changed metadata; identical catalog/version
checks update the last check without changing the displayed revision time.
Nonempty configured descriptions override observed descriptions. Configured
tools absent from the observed list remain explicitly declared metadata. Exact
schemas and invocation remain live. Wirecmd does not manage provider version
resolution or release acquisition in this slice.

## Storage and failure semantics

Private versioned metadata resides under the Wirecmd XDG state root in
`observations-v1`. Opaque keyed identifiers protect configuration identity.
Raw configurations, resolved secrets, credential URLs and upstream schemas are
excluded. Use private permissions, reject inconsistent or unsafe state, serialize
concurrent writers and replace state atomically. Reserve observation and identity
check ordering before upstream work, so older completions cannot overwrite
newer observations or resurrect revoked credentials. No age-based expiry is
imposed. Store stable error codes independently of the last good catalog.

Ordinary invocation/discovery retains its current result and exit contract;
optional persistence failure is diagnostic, explicit refresh reports errors.
The private daemon protocol is 17. The daemon provides redacted version and
opaque runtime identity evidence; the invoking CLI persists observations in its
own state context. The daemon also invalidates observations in its own state
context on known OAuth changes, and conveys invalidation evidence to clients.
If the client and daemon use different state directories and the client cannot
consume that evidence, offline observations may remain historical until a live
check. Neither a provider failure nor inventory capture retires unrelated sessions.

Qualification covers direct and daemon discovery, explicit activation, scope
and configuration differences, configured description overrides, version and
same-version revision changes, complete empty lists, credential invalidation,
partial failures, ordering, private state and unchanged live invocation/help.

Local binary qualification used an isolated synthetic stdio MCP server reporting
version `1.2.3`. A direct project refresh and regeneration exposed its observed
tool, description and version in the generated skill body. Codex CLI 0.179.0
with `--disable omit_skill_descriptions debug prompt-input hello` exposed the
observed tool name before loading the skill, as intended. Tool descriptions and
reported provider version are available in the body. Actual inference and
refresh of already-loaded model context were not exercised.
