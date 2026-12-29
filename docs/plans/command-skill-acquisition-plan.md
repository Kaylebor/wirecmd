# Command-based skill acquisition

Status: accepted fifth slice of managed capability discovery.

Some upstream installers produce complete skills but also configure agent harnesses.
A configured command source permits a cooperating installer to run in disposable
staging directories and import exactly one declared skill package.

```kdl
wirecmd {
  exec "example" {
    command "example-tool"
    skill "example-guide" {
      command "example-installer" {
        arg "--non-interactive"
        arg "--output"
        arg "skills/example-guide"
        env MODE="copy"
        output "skills/example-guide"
      }
    }
  }
}
```

The complete command source replaces any weaker source for that association.
The executable and arguments are fixed structured values, with the same
invocation-context template behavior as configured exec. Environment values
can explicitly resolve configured `env://` or `age://` secrets. For global
installation, secret selection uses global scope; project installation uses
workspace scope. The associated provider's instance scope is independent.
Use absolute paths or invocation templates for inputs located outside staging.
`output` is required and identifies a clean relative directory below staging; it
cannot be the entire staging root.

```sh
wirecmd skill sync global -- example-guide
wirecmd skill sync project -- example-guide
```

A command source requires explicit selection with `-- NAME`. Batch sync reports
that selection is required and continues acquiring independent local and Git
sources. Install, regenerate, status and automatic regeneration never execute
installers or resolve their secrets. A known provider-version mismatch or an
unmanaged destination blocks installation before execution. An existing command
publication may be refreshed explicitly even if its source configuration or
skill version stays the same. The resulting content digest identifies its
observed revision. An unchanged package keeps its existing publication.

Execution uses the local account and a private disposable directory. The
child's CWD and `PWD` are the staging root, `HOME` is its `home` subdirectory,
`CODEX_HOME` is `home/.codex`, and `XDG_CONFIG_HOME`, `XDG_DATA_HOME`,
`XDG_STATE_HOME` and `XDG_CACHE_HOME` are conventional directories under the
staged home. `XDG_RUNTIME_DIR`, `XDG_CONFIG_DIRS`, `XDG_DATA_DIRS` and `TMPDIR`
point to private directories within staging. `WIRECMD_SKILL_STAGE` identifies
the staging root for cooperating installers. These environment names are reserved.
The child inherits PATH, receives `CI=1` by default, and receives explicitly
configured environment assignments. Ambient credentials and unrelated environment
values are omitted. The invocation context for template expansion and secret
selection still describes the real global or project context. Executable
resolution follows existing configured exec semantics.

The installer receives EOF on stdin and must complete synchronously. Its raw
stdout and stderr are discarded. The explicit two-minute per-package deadline
uses configured exec process cancellation. A successful command must produce a
real directory at the declared output path, with no symlink components.
The ordinary managed package publisher copies and validates that directory.
Exact resolved secret values and known URL-escaped variants are rejected in
file names, file contents and decoded manifest metadata, using ephemeral
comparison only. Failed acquisitions leave prior publications intact. Staging
is removed after success or failure; supporting files outside the declared
output, such as generated harness settings or AGENTS.md, are not imported.

Staging redirects cooperating installers and is not filesystem confinement.
Wirecmd emits a warning before execution. Select trusted installers that support
noninteractive, synchronous operation and respect HOME, CWD and configured target paths.
An installer may still access absolute paths, network or other account resources,
or leave detached descendants. Transformed secrets cannot be generally detected.
Future isolation can use environment-appropriate backends such as Bubblewrap,
other OS facilities or containers, with a clear warning when confinement is
unavailable. The current acquisition and publication boundary does not require
a specific isolation backend.

MCP-based acquisition remains deferred pending a demonstrated provider
contract for returning a complete local artifact or retrievable package.
For instance, Context7's setup CLI fetches its own skill files and can modify
agent configuration and instructions; this is a command acquisition use case.
[Vercel's skills CLI](https://github.com/vercel-labs/skills/blob/main/docs/commands.md)
supports local and pinned Git sources, explicit agent targeting, copying and
noninteractive installation. These upstream behaviors are configurator choices.

Local qualification used the installed Context7 CLI 0.13.6 with its `setup
--cli --codex --project --yes` command, a synthetic API key and a Node preload
that disabled network access. The bundled fallback produced `.agents/skills/find-docs`.
Wirecmd published that complete package and verified the skill file. The temporary
AGENTS.md and Context7 credential file remained outside the imported output,
and the synthetic key was absent from the published package.
