# Configured command execution proposal

Status: non-authoritative research note. The initial local command contract
is documented in the [configuration reference](../configuration.md#configured-commands).
The options below record the original design discussion.

## Purpose

Shell callers sometimes need to run an ordinary command that requires a
credential, such as a database client, an API client, or a deploy script.
Wirecmd currently resolves secrets for its MCP and LSP providers. A named
command profile would let a person, agent, or script run a configured command
and use its result without reading the credential or putting it in the
calling shell's environment. Wirecmd would resolve the credential when
needed and supply it to the child process.

```
agent -> wirecmd exec NAME -> resolve secrets -> child process
              ^                                       |
              | stdout/stderr, redacted               |
              +---------------------------------------+
```

## Fit with the accepted direction

Applying the decision test in the [product thesis](../product-thesis.md):

1. It is not required by an upstream protocol.
2. Secret resolution, explicit materialization, redaction, and process
   lifecycle are generic runtime invariants Wirecmd already owns.
3. Which command runs and where each value goes is provider semantics and
   belongs in user configuration.

The proposal therefore treats an executed command as a configured provider with
its own definition, not as a policy engine, workflow language, or sandbox. It
reuses the existing closed secret registry (`env`, `age`) and the existing
`(secret)` annotation.

It touches items the roadmap lists as deferred: secret-file templating and
inherited-environment hardening. Arbitrary secret-provider commands and
provider plugins are not part of this proposal. Wirecmd would run a command as
a consumer of secrets, not as a source of them.

## Proposed shape (illustrative)

KDL 2, no new format. Names and syntax are for discussion.

```kdl
wirecmd {
    exec "db-query" {
        command "/usr/bin/psql"
        arg "--host" "db.internal"
        env "PGPASSWORD" (secret)"age://DB_PASSWORD"
    }
    exec "gh-api" {
        command "/usr/bin/gh"
        env "GH_TOKEN" (secret)"age://GITHUB_TOKEN"
    }
}
```

```
wirecmd exec db-query -- -c 'select 1'
```

The command is an executable plus structured arguments, never a shell string,
matching the existing stdio provider model. Secrets resolve once per
invocation, are passed to the child only, and are not cached by the daemon.

### Delivery destinations

- **Environment value.** The default and preferred destination. It stays out of the
  command line and the caller's environment.
- **Standard input.** For tools that read a secret from stdin
  (`--password-stdin` and similar). One secret per profile.
- **Argument.** Allowed because stdio arguments already accept `(secret)`, but
  documented as the weakest option: the value is visible to same-user process
  listings while the child runs and many tools echo arguments in errors.
- **Rendered file.** A private temporary file (`0600`, in a `0700` directory,
  removed after exit) whose path is exposed through an environment value. This
  overlaps the deferred secret-file templating item and needs its own decision.
  A private mount-namespace overlay for tools with hard-coded config paths is
  Linux-specific and is out of scope here.

### Caller-supplied arguments

A profile may declare that arguments after `--` are forwarded to the
configured executable. Fixed commands can omit that declaration. In the
example, `db-query` forwards `-c 'select 1'` so callers can supply a query.
The database account's permissions determine which queries can run. The
configurator chooses the executable, fixed arguments, and whether forwarding
is useful for that command.

## Output and redaction

Child stdout and stderr stream through Wirecmd. Before bytes reach the caller,
Wirecmd replaces the resolved values and a fixed set of encodings with a stable
marker:

- the exact value;
- base64 at all three alignments, URL-encoded, JSON-escaped, and hex forms;
- matches that span read boundaries, using a held-back tail of `len - 1` bytes.

This is a tripwire for accidents such as verbose logging or an echoed header,
not a security boundary. It does not catch derived or partial values, hashes,
or secrets the child writes to files the caller later reads. The child's exit
code is preserved. A redaction event emits a diagnostic on stderr that names
the profile and secret reference, never the value. Stdout remains composable.

## Security boundary

The boundary matches the [age secrets plan](../plans/age-secrets-plan.md): the
feature protects against accidental inspection and ordinary diagnostic
leakage. It does not protect against a hostile same-user process, a child that
is authorized to receive the secret, or a secret already inherited through the
environment.

Profiles would follow the existing configuration trust model. Automatic
workspace discovery trusts a directory recursively, including later edits to
its configuration. Explicit `--config` paths are selected by the caller.
Anyone allowed to edit a loaded profile can change the command that receives
its credential. See the [discovery plan](../plans/discovery-plan.md).

Hardware-backed age identities may request local authorization. Whether a
prompt occurs on each resolution depends on the identity setup. Document and
qualify that behavior for any setup described as requiring per-use approval.

## Non-goals

- A command allowlist or policy language beyond the fixed profile.
- Shell strings, pipelines, or a workflow language.
- A sandbox for the child or a claim of protection from a hostile same-user
  process.
- Secret-provider plugins, arbitrary provider commands, or a new
  configuration format.
- Persisting or caching plaintext, including in the daemon.

## Open decisions

1. Is a command-execution family in scope, or should this stay a documented
   pattern around `age` and the shell?
2. How should a profile declare its caller-argument interface?
3. How should a one-shot command use the daemon for secret resolution and
   process lifecycle while preserving the explicit direct path?
4. Rendered-file delivery and its relationship to deferred secret-file templating.
5. Redaction encoding set and the stderr diagnostic contract.
6. Stdin delivery: one secret per profile, or a declared binding.
7. Naming: `exec` collides with shell vocabulary. `run` or `invoke` may fit
   better.

## Future research: execution across a socket boundary

Explore whether a caller and daemon could use different filesystem views or
run on different hosts. One example is a container connecting through a
mounted Unix socket to a daemon that can access a host-side database socket,
configuration directory, or hardware-backed identity. Research what access
to the socket authorizes and how caller paths and project context map into
the daemon's environment. Keep this outside the initial command execution
slice.

## Qualification sketch

If promoted, qualification would use sentinel secrets and cover:

- a child that echoes the value, its base64 form, and a value split across
  reads;
- direct and daemon-backed equivalence, including exit codes and stderr;
- cancellation stopping the whole process group;
- a file-delivery cleanup check after normal exit, signal, and daemon restart;
- the existing trust rules for automatic discovery and explicit configuration; and
- a hardware-backed identity authorization exercise on Linux and Apple
  Silicon, recorded under the existing macOS qualification plan.

## Provenance

This note comes from a design discussion about giving shell-capable agents
credentials without exposing them to the model. It is not backed by an
implementation or by tests, and the encoding and approval behavior described
above are design intent.
