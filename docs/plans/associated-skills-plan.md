# Associated provider skills

Status: accepted fourth slice of managed capability discovery.

Configure skills on MCP, LSP or exec providers. A skill package supplies domain
knowledge, examples and supporting resources; the generated Wirecmd skill
advertises its association and how to translate upstream calls into Wirecmd.

```kdl
wirecmd {
  mcp "docs" {
    stdio "docs-server"
    skill "docs-guide" {
      git "https://example.org/docs-skills.git" {
        ref "v1.2.3"
        path "skills/docs-guide"
      }
      provider-version "1.2.3"
    }
    skill "local-guide" { local "skills/local-guide"; }
    skill "existing-guide" { reference "skills/existing-guide"; }
  }
}
```

Relative local and reference paths resolve against the configuration file that
declared the source. Git defaults to `HEAD` and repository root. Git accepts
local repositories, HTTPS, SSH and file sources, without inline credentials,
remote helpers or interactive terminal authentication. Fetch uses an isolated
bare repository; the selected tree is copied without checkout or executing
package contents. Symlinks within packages, submodules and Git LFS pointers are
unsupported. Supply ordinary files and directories, including supporting scripts
as inert files. Git may reject fetching an unadvertised commit.

Each named association composes by provider and skill name. A stronger layer
can replace the entire source, or independently replace `provider-version`.
An empty version clears the constraint. `skill "NAME" #false` removes the
inherited association. Configured skill metadata does not change retained
provider execution identity.

```sh
wirecmd skill sync global|project [SKILLS_DIR] [-- NAME]
wirecmd skill remove global|project NAME [SKILLS_DIR]
wirecmd skill status global|project [SKILLS_DIR]
wirecmd skill regenerate global|project [SKILLS_DIR]
```

Sync explicitly acquires configured packages, with independent outcomes and a
two-minute acquisition deadline per package. A reference is inspected in place.
Install, regenerate and status remain offline and do not launch providers.
The configured provider launcher retains responsibility for version acquisition.
A full commit hash can reuse an intact current publication offline. Floating Git
refs are fetched again explicitly; local packages are read again. Changed content
at the same declared version creates a new revision. Unchanged content and
metadata retain the current publication. Acquisition failures preserve the last
published package and allow other associations to proceed.

Wirecmd validates the Agent Skills name and YAML frontmatter, and publishes a
complete private package copy via an owned symlink in the selected skills directory.
Managed copies include a Wirecmd usage note immediately below the original
frontmatter. The note identifies the configured provider and directs readers to
Wirecmd help for invocation syntax and live schemas. The published digest covers
the note. The original source and in-place references are unchanged. Sync an
older managed copy again to publish the usage note.
The link target and manifest live in private XDG state. Existing unrelated,
modified or ambiguously owned destinations are refused. Names `wirecmd` and
`wirecmd-project` are reserved. Each skill name must be distinct in the selected
configuration context. Global and project scopes can independently publish
identically named upstream skills; harness duplicate-name handling may vary.
Use the per-scope generated guidance to identify the intended package path.
Remove verifies ownership and unlinks the publication,
including after an association is removed from configuration. Previous revision
copies are retained; cleanup and rollback commands are future work.

Skill metadata version, source revision, package digest and configured exact
provider-version are independent. Compare the constraint with the applicable
historical reported MCP implementation version, if available. An observed match
is historical evidence, an unknown version permits explicit installation and is
reported as unverified, and a known mismatch blocks installation. Existing
publications survive mismatches; status and regenerated guidance flag them.
Status distinguishes the desired constraint from the installed package constraint.
Version acquisition and skill acquisition are independent, and a declared
skill metadata version alone establishes neither provider compatibility nor
current tool availability. LSP and exec lack applicable version observations
in this slice. Upstream skills may assume different call patterns; inspect live
Wirecmd schemas and use its lossless JSON path where appropriate.

[Command sources](command-skill-acquisition-plan.md) use the same publication
boundary, with explicit targeted synchronization and disposable staging.

Local qualification used a pinned Git commit with a skill in a repository
subdirectory and a supporting file. An isolated Codex CLI session with
`--disable omit_skill_descriptions` exposed both the associated skill
description and the generated Wirecmd skill in the initial prompt.
