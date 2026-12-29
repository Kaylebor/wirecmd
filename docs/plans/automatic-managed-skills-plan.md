# Automatic managed skill synchronization and configuration adoption

Status: accepted sixth slice of managed capability discovery.

## Managed installations

Successful `wirecmd skill install` and `wirecmd skill regenerate` register the
generated installation for automatic reconciliation. A project `skill sync`
also registers its publication target, including an offline pinned revision
reuse, so project-owned external links can be withdrawn after trust revocation.
A registration identifies scope, canonical installation anchor, relative skills
directory, global configuration namespace, and relevant trust boundary. It
contains no provider arguments, environment values, credentials or acquired
skill content. Private versioned XDG state uses atomic writes and per-target
cross-process locking. Status reports registration separately from file freshness.

The running daemon reconciles registered targets at startup and when relevant
inputs change. Explicit inventory refresh, forget, associated skill sync and
removal also reconcile applicable registered guidance offline. The daemon stays
in its existing foreground process lifecycle. Installation does not start it.
A deleted generated file stays deleted until another explicit install. A modified
or unmanaged file is preserved and reported for user action. Invalid or
unavailable configuration leaves the last intact generation in place while the
context remains trusted. A registration also tracks project external publications
when the generated file is absent.

A portable change detector polls file identity, mode, size and modification time
at two-second intervals, sharing metadata observations across registered targets.
It checks relevant discovered config candidates (including initially absent ones),
trust and observation state, generated skill paths, associated link destinations,
and referenced skill files. Changes trigger fresh trusted discovery and rendering.
A thirty-second fallback reconciliation catches missed changes or unusual filesystem
behavior. Idle polling avoids parsing config or hashing package trees on every pass.
User edits and atomic replacement both change the monitored inputs. Native file
notifications can reduce idle polling at larger scale, but require additional
cross-platform handling of directory creation, file replacement, event loss, and
filesystem support. The current detector uses existing standard-library facilities.

Regeneration never launches a provider, runs an acquisition command, resolves
secrets or performs Git acquisition. Explicit acquisition and provider discovery
retain independent authorization and failure handling. A daemon with a different
canonical global configuration or state namespace leaves another namespace's
registrations alone. Harnesses determine how quickly they expose updated skill
metadata and already loaded skill bodies may require reloading or a new session.

## Configuration adoption and retained sessions

The CLI and daemon independently load the selected ordered configuration and
verify the same static semantic fingerprint, including the effective declared
project root. A stale request fails with `config_mismatch` and can be retried
using fresh configuration. Regular-file descriptor validation prevents a
replaced FIFO or other special file from blocking daemon configuration adoption.
With matching global configuration and state namespaces, the daemon also verifies
fresh trusted discovery before accepting the source chain. Alternate client
namespaces retain caller-resolved discovery and request-time configuration
verification; background reconciliation is confined to the daemon's namespace.

A changed configuration snapshot is adopted before an applicable new request.
Registered project and global changes also reconcile known daemon contexts
without starting providers. Discovered consumer identity includes canonical CWD,
discovery context and configuration/state namespaces, allowing source-chain
replacement to detach obsolete consumers. Explicit configuration uses its
ordered paths. Preserve retained-instance identity across adoption whenever the
materialized startup configuration, scope, ownership and relevant credential
configuration remain compatible. Track each consuming configuration context;
retire an obsolete instance only once its last interested context is displaced.
Let an already admitted active operation finish and report lost continuity
honestly on replacement. Admission of outdated requests and publication of
superseded startups are checked against the current snapshot. Background
reconciliation conservatively retires affected sessions if root resolution
changes and the unchanged materialized identity cannot be established offline.
It never resolves credentials or probes Git merely to retain a session.

Explicit `wirecmd daemon reload` remains the global generation boundary. It
retires every retained instance and clears cached configuration and secret-pool
metadata. Automatic adoption preserves unrelated continuity with the existing
materialized execution and sensitive identity rules.

## Trust revocation

Revoking effective project trust withdraws intact owned generated guidance and
associated managed symlinks in registered project targets, including orphaned
associations removed from configuration. Retained version copies, independent
references, global publications and unrelated or user-modified files are
preserved. The trust operation reconciles withdrawal synchronously, including
when the daemon is unavailable, and reports files requiring manual handling.
The daemon detects trust-state changes independently of registration deletion and
reconciles matching discovered consumers, including nested invocation directories.
Another trusted ancestor may still grant effective trust. Reinstallation is
explicit after a withdrawn project is trusted again.

## MCP tool-list notifications

Complete discovery updates opted-in historical observations, which trigger
generated skill reconciliation. The pinned MCP SDK handles tool-list-change
notifications. Retained stdio sessions install a bounded dirty signal through the
SDK handler; a separate daemon worker coalesces changes and refreshes the same
session only when an existing complete observation matches its current opaque
execution and authentication evidence. It does not create capture authorization,
overwrite a mismatching identity, displace an in-flight explicit refresh, or
launch a cold provider. Failures preserve the applicable last complete catalog.
Notification work is separate from the offline skill watcher and normal provider
lifecycles. Automatic remote/OAuth notification refresh remains deferred until
its transport cancellation and authentication behavior is qualified.

## Qualification

Isolated tests exercise daemon startup reconciliation, atomic configuration
replacement, manually deleted generated files, explicit offline package updates,
trust revocation of owned links (including pinned reuse), nested daemon consumers,
source-chain changes, stale-client requests, declared-root identity, retained
shared sessions, alternate namespaces, and FIFO substitution. A synthetic stdio
MCP provider adds a tool dynamically and sends the SDK notification; its opted-in
catalog and generated skill update without another discovery call. Forget removes
that historical exposure. The test does not require external network or real
credentials.

An isolated Codex CLI 0.180.0 qualification replaced a registered global config
atomically while the daemon was running. The generated skill updated without
another Wirecmd invocation, and `codex --disable omit_skill_descriptions debug
prompt-input hello` exposed the new provider names in the initial prompt. The
replaced name was absent, and no configured provider was launched.
