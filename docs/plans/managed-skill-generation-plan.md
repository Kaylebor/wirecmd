# Managed skill generation

Status: accepted second slice of the managed skills initiative.

## Interface and context

```sh
wirecmd skill install global|project [SKILLS_DIR]
wirecmd skill regenerate global|project [SKILLS_DIR]
wirecmd skill status global|project [SKILLS_DIR]
```

Global installation uses only the global configuration and creates the
`wirecmd` skill. Project installation uses trusted effective configuration at
the canonical current directory and creates `wirecmd-project`. The project
anchor is the selected directory, even when provider lifecycle ownership uses
a different resolved project root. Descendants can have additional overrides;
the generated skill identifies its anchor and advises live discovery there.
Global and project names are distinct so discovery need not depend on a
harness's duplicate-name precedence. Nested installations may still coexist;
their inventory identifies the directory to which it applies.

The default `SKILLS_DIR` is `.agents/skills` beneath the home directory or the
project anchor respectively. A caller may explicitly choose another directory
within that installation root, for example `.claude/skills`. The skill name is
appended to it. Scope selects skill placement and metadata context independently
of configured provider instance scope. No agent harness configuration files
are modified. Generation accepts automatic configuration discovery only, and
does not contact the daemon, resolve secrets, start providers, or probe Git.
An absent configuration produces an empty inventory and usable configuration
guidance. Invalid or untrusted configuration fails using the existing errors.

## Generated document

The binary embeds the bundled skill instructions. Generation adds an inventory
of all configured providers, declared MCP tool metadata, LSP selectors and
configured command names. It includes the purpose descriptions with control
characters escaped and distinctly presented as configuration data. It never
materializes provider values or includes commands, arguments, wired endpoints,
environment values or secret references from configuration. The skill
description is limited to 1,024 characters; the body retains the complete
inventory, including tools with empty descriptions. An optional literal
`skill-selection-hint` composes as a scalar with explicit empty clearing.
Generation places it after the bundled guidance and before provider and tool
metadata. It accepts up to 160 Unicode characters after trimming whitespace
and applies only to the generated skill description. The
[observed inventories slice](observed-inventories-plan.md) adds applicable
historical tool metadata through explicit refresh and regeneration.

Generated documentation links target the version's repository tag or commit
when available. Development builds are labelled as such and may have differing
documentation, including a fallback to `main` when revision information is
absent. The embedded instructions are from the installed binary itself. The
skill states its Wirecmd version in frontmatter and its body, and the status result identifies the running
binary version. Release-version matching of associated provider-authored skills
is a later acquisition contract.

## Ownership and publication

Install and manual regeneration are local operations. [Automatic synchronization](automatic-managed-skills-plan.md)
registers intact installations for daemon reconciliation. The managed artifact is
one `SKILL.md` file with a versioned ownership marker, selected installation
anchor identity and content digest. An
existing unmanaged or edited skill is a collision requiring deliberate user
handling. An intact stale installation is updated with `regenerate`; `install`
is idempotent for a current artifact. A missing installation requires `install`.
Status is read-only and reports `missing`, `current`, `stale`, `modified` or
`unmanaged` relative to the selected configuration and binary. The status path
and scope identify the installation. Unrelated files are preserved. Generated
instructions direct agents to read an optional user-maintained `LOCAL.md`
beside `SKILL.md` for local routing preferences.

Publish only inside the selected installation root, reject symlink components
and special files, and use private modes for newly created files and directories.
Serialize cooperating publishers at the destination and atomically publish a
complete file. An installation created for a different anchor is a collision.
The marker is drift detection rather than a security boundary against arbitrary
same-user processes. Registrations and background reconciliation are defined by the
automatic synchronization contract.

## Qualification

Cover offline help and generation, empty and effective trusted configurations,
global isolation from project overrides, explicit destinations, data rendering
and description limits, version and documentation links, managed ownership,
collision refusal, atomic publication and concurrent publishers. Demonstrate
discovery in an actual supported harness using a temporary configuration and
installation root. Record whether the harness exposes descriptions and refreshes
an already loaded skill; automatic regeneration is defined in its own contract.

In local qualification, Codex CLI 0.179.0 discovered both skills by name and
path with an isolated home and project. Its default prompt inventory omitted
skill descriptions. The diagnostic command
`codex --disable omit_skill_descriptions debug prompt-input hello` exposed
the provider descriptions in the model-visible prompt. After editing a synthetic
project description and regenerating the project skill, a fresh diagnostic showed
the new description and omitted the old one. This establishes discovery and
fresh-session metadata refresh; model selection and refresh during an already
loaded session were not exercised. No real harness settings were changed.
