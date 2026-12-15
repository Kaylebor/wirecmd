# Wire Command (`wirecmd`)

**Use MCP servers and language servers from any shell-capable AI agent,
without depending on native MCP or LSP integrations in its harness.**

Wirecmd is a shell-native capability runtime with a persistent local daemon.
Configure providers outside your AI harness, discover their tools on demand,
and reuse them across agents, terminals, scripts, and CI. MCP and LSP are the
supported capability families today; ordinary shell tooling is the integration
layer.

## Why Wirecmd?

- **Portable integrations:** share provider configuration across shell-capable
  agents rather than maintaining a separate setup for each harness.
- **On-demand discovery:** inspect tools and argument schemas only when needed,
  instead of injecting the entire tool inventory into the model's context.
- **Shell composition:** combine provider calls with Git, jq, ripgrep, and other
  commands in one script, without a model round trip for every intermediate step.
- **Persistent sessions:** retain initialized MCP connections and language
  servers across CLI invocations while their retained identity remains valid.
- **Project-aware or shared providers:** reuse an account-level MCP service
  across projects, while keeping project-specific language servers or MCP
  instances rooted in their own workspaces.
- **User-managed credentials:** configure environment-backed or age-encrypted
  secrets and supported OAuth flows outside the agent harness.

```text
agents / humans / scripts / CI
             |
             v
      wirecmd CLI (shell)
             |
             v
       local daemon
       /     |     \
      v      v      v
 project A  global  project B
  Go LSP     MCP    TypeScript LSP
```

The diagram illustrates one possible configuration. Providers are configured
explicitly; Wirecmd does not install servers or infer their semantics.

## Supported capabilities

- MCP tools and resources over stdio, Streamable HTTP, and legacy HTTP+SSE;
- SDK-backed OAuth for protected Streamable HTTP servers;
- native, selector-routed LSP navigation, references, hover, signature help,
  document and workspace symbols, and pull diagnostics;
- KDL 2 configuration with automatic discovery, workspace trust, and optional
  age-backed secret stores; and
- a foreground local daemon that retains upstream sessions between commands.

Normal MCP and LSP calls use the daemon and fail clearly when it is unavailable.
`--direct` is the explicit one-shot path for testing and diagnosis; Wirecmd
never falls back to it silently.

## Install

Wirecmd requires Go 1.26 or newer. Install the latest release with:

```sh
go install github.com/Kaylebor/wirecmd@latest
wirecmd --version
```

To install v0.6.0 exactly:

```sh
go install github.com/Kaylebor/wirecmd@v0.6.0
```

Linux and macOS are supported; see [release readiness](docs/release-readiness.md)
for the qualification boundary and runtime prerequisites.

## First call

Save a minimal workspace configuration as `.wirecmd/config.kdl`, replacing the
command with an installed stdio MCP server executable and its actual arguments:

```sh
mkdir -p .wirecmd
```

```kdl
wirecmd {
    mcp "local" {
        stdio "/absolute/path/to/mcp-server"
    }
}
```

Trust the workspace once before automatic discovery can use its configuration:

```sh
wirecmd config trust .
```

For a locally buildable example with `set_value` and `read_value` tools, follow
the [test fixture instructions](testdata/legacy-mcp/README.md) and use the
fixture's absolute executable path.

Start the foreground daemon in one terminal:

```sh
wirecmd daemon run
```

On Linux, `XDG_RUNTIME_DIR` must be an absolute, private, same-user directory;
the login session normally configures it.

Then discover the configured server and invoke its tools from another:

```sh
wirecmd mcp
wirecmd mcp local
wirecmd --help mcp local tool set_value
wirecmd mcp local tool set_value --value hello
wirecmd mcp local tool read_value
```

The daemon retains initialized sessions, so the example value survives across
separate CLI invocations. Use the server's discovered tool names and focused
help for other configurations.

## Use from an agent or script

An agent needs shell access to Wirecmd, the relevant configuration, and the
running daemon. It can start with `wirecmd mcp`, inspect a selected provider,
and request focused help before invoking an unfamiliar tool. There is no need
for the harness to register every MCP tool or understand the upstream protocol.

For example, after configuring the fixture in the first-call walkthrough,
a shell script can invoke both tools without a model decision in between:

```sh
wirecmd mcp local tool set_value --value hello &&
    wirecmd --format json mcp local tool read_value
```

For code navigation, configure a language server and its file selectors (see
[LSP configuration](docs/configuration.md#lsp-definitions)). From a matching
workspace, use the same CLI for read-only inspection, for example:

```sh
wirecmd lsp document-symbols --file main.go
wirecmd lsp diagnostics --file main.go
wirecmd lsp definition --file main.go --line 12 --column 5
```

The file and position are illustrative and must exist in the selected project.
Wirecmd is not an editor, agent harness, or sandbox; the execution environment
still controls shell access and permissions.

## Configured commands

Run a named local command with `wirecmd exec NAME`. A profile can supply
credentials in the child environment. Start with `wirecmd --help exec`. See the [configuration reference](docs/configuration.md#configured-commands).

## Configuration

Wirecmd can compose global configuration with trusted `.wirecmd/config.kdl`
files in the current workspace. Repeated `--config PATH` options instead
provide the complete ordered source list and bypass automatic discovery and
trust checks; an explicit path may use any filename.
After changing configuration used by the daemon, run:

```sh
wirecmd daemon reload
```

### Global configuration and project-scoped sessions

Configuration location and instance scope are independent. A provider can be
configured once in the global user configuration while running a separate
instance for each resolved project root. Project configuration can also add
or override definitions.

For example, the following global configuration combines a shared remote
account service with a project-scoped language server. Replace the illustrative
endpoint and executable with real ones:

```kdl
wirecmd {
    mcp "account-service" {
        scope "global"
        http "https://service.example.test/mcp"
    }
    lsp "typescript" {
        selector language-id="typescript" pattern="**/*.ts"
        stdio "typescript-language-server" {
            arg "--stdio"
        }
    }
}
```

- `workspace` (default): lifecycle ownership and provider root follow the
  canonical project root, not every literal subdirectory visited by an agent.
- `global`: lifecycle ownership and the default provider root belong to
  Wirecmd's global configuration directory. Equivalent providers can reuse a
  retained instance across projects. Global HTTP and SSE providers can be
  context-free; global stdio MCP and LSP providers require that directory.

Reuse still depends on startup-affecting configuration and sensitive identity.
A change in credentials or a materialized context value can require a separate
instance even when scope is global. Wirecmd resolves the project root using an
explicit `root`, the nearest workspace configuration, and optional Git
discovery, with documented fallbacks. See [scope behavior](docs/configuration.md#project-root-and-scope-behavior).

An MCP definition selects exactly one of stdio, Streamable HTTP, or legacy
HTTP+SSE. LSP definitions supply executables, arguments, environment, language
IDs, and selectors.

### Credentials and invocation context

Secret references keep literal credentials out of configuration files. For
example, in the `stdio` block of a configured provider:

```kdl
env ACCESS_TOKEN=(secret)"env://ACCESS_TOKEN"
env API_KEY=(secret)"age://API_KEY"
```

`env://` reads the invoking CLI environment; `age://` resolves a selected
secret from encrypted stores using the configured age identities. Global
providers use the global age store, while workspace providers can use the
trusted workspace-to-global lookup. Wirecmd resolves only the selected
provider's references and redacts resolved values from Wirecmd-controlled
output. This is not a security sandbox against hostile same-user processes.
See [secret references](docs/configuration.md#secret-references) and the
[age secrets plan](docs/plans/age-secrets-plan.md) for setup and boundaries.

Provider inputs can explicitly materialize call context with `(template)` and
`${wirecmd.cwd}`, `${wirecmd.project-root}`, or `${wirecmd.global-root}`. This
works in stdio executable, argument, and environment values, HTTP/SSE and OAuth
values, and the corresponding LSP stdio fields. Templates are single-pass and
do not interpolate secrets or change Wirecmd control fields. See the
[configuration reference](docs/configuration.md#context-templates) for the
exact syntax and lifecycle effects.

LSP definitions may also provide one arbitrary strict JSON
`initialization-options` value. Adding `(template)` expands the same context
references only inside JSON string values, which keeps the JSON structure and
numbers under the configurator's control. Wirecmd does not infer server-specific
options, expose the document in status, or interpolate secrets into it.

See the [configuration reference](docs/configuration.md) for the complete KDL
surface, discovery and trust rules, transports, secrets, OAuth, and LSP setup.

## Using Wirecmd

Start with the built-in help:

```sh
wirecmd --help
wirecmd --help daemon
wirecmd --help config
wirecmd --help auth
wirecmd --help lsp
```

Administrative and LSP help is offline. MCP server and focused tool help uses
live upstream metadata, so it requires the daemon or an explicit `--direct`
invocation.

Structured results default to compact JSON when piped. Configured commands
stream child output with configured secrets masked. Agents
using a PTY can request deterministic machine presentation with
`--format json --color never`. Diagnostics go to stderr, and structured errors
include a recovery action when one is available.

`go install` installs only the binary. From a checkout, install Fish completion
manually:

```fish
mkdir -p ~/.config/fish/completions
cp completions/wirecmd.fish ~/.config/fish/completions/wirecmd.fish
```

The completion reads local configuration only and never starts a server,
contacts the daemon, resolves secrets, or opens OAuth.

## Learn more

Agents can use the [bundled Wirecmd skill](skills/wirecmd/SKILL.md) for
command discovery and examples. The skill is available from the source checkout.

- [Documentation index](docs/README.md): reading paths for users, contributors,
  and maintainers.
- [Configuration reference](docs/configuration.md): practical setup and exact
  configuration behavior.
- [Age secrets](docs/plans/age-secrets-plan.md): encrypted secret stores and their
  security boundary.
- [Product thesis](docs/product-thesis.md): product direction and boundaries.
- [Current roadmap](docs/roadmap.md): shipped baseline and open decision queue.
- [Development guide](docs/development.md): contributor workflow, verification,
  review, and change hygiene.
- [LSP plan](docs/plans/lsp-plan.md): native navigation and inspection contract.
- [Scope and context plan](docs/plans/scope-context-plan.md): project-root
  resolution, workspace and global ownership, and scope-separated secrets.
- [Context templates and LSP initialization options](docs/plans/context-templates-plan.md):
  explicit context materialization and the accepted initialization JSON contract.
- [Output contract](docs/plans/output-plan.md): terminal, JSON, and color behavior.
- [Onboarding and completion](docs/plans/onboarding-plan.md): help and Fish
  completion contracts.
- [Release readiness](docs/release-readiness.md): installation, compatibility,
  qualification, and publication policy.

Agents should start with the repository primer in [AGENTS.md](AGENTS.md);
contributor and maintainer procedures are in the
[development guide](docs/development.md).

## License

Wirecmd is licensed under the [Apache License 2.0](LICENSE).
