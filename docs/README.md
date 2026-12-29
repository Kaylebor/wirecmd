# Wirecmd documentation

Start with the repository [README](../README.md) for an introduction,
installation, and the first commands to run.

## Use Wirecmd

- [Configuration reference](configuration.md) documents the implemented KDL
  surface, discovery and composition rules, transports, secrets, and LSP
  selectors.

## Understand and maintain the project

- [Product thesis](product-thesis.md) defines the product direction and scope.
- [Current roadmap](roadmap.md) records the shipped baseline and open decision
  queue.
- [Development guide](development.md) defines repository workflow,
  verification, dependency decisions, review, and change hygiene.
- [Release readiness](release-readiness.md) defines installation,
  qualification, versioning, and publication policy.

## Design records and working material

- [`plans/`](plans/) contains authoritative contracts, completed milestone
  records, and qualification plans. A file named as a plan is not necessarily
  future work; check its status at the top of the document. The accepted plans
  are:

  - [Age-backed secrets](plans/age-secrets-plan.md): provider routing, store
    discovery, resolution, reuse, and the security boundary.
  - [Onboarding and completion](plans/onboarding-plan.md): administrative help,
    MCP command structure, and private Fish completion.
  - [Live help metadata](plans/help-metadata-plan.md): conventional suffix help
    and live MCP server and tool help.
  - [Output](plans/output-plan.md): contextual presentation, JSON, and color.
  - [MCP resources](plans/resources-plan.md): listing, reading, pagination,
    normalization, and redaction.
  - [Legacy HTTP+SSE](plans/sse-plan.md): SDK-backed compatibility and the OAuth
    boundary.
  - [Configuration discovery](plans/discovery-plan.md): trusted automatic
    discovery and explicit configuration behavior.
  - [HTTP values](plans/http-values-plan.md): typed query and header values.
  - [OAuth](plans/oauth-plan.md): transparent authorization and encrypted
    credential persistence.
  - [LSP](plans/lsp-plan.md): server-neutral navigation, signature help,
    inspection, pull diagnostics, routing, and lifecycle.
  - [Initial validation](plans/validation-plan.md): acceptance criteria and the
    completed first validation milestone.
  - [Protocol compatibility](plans/compatibility-plan.md): supported MCP
    protocol qualification.
  - [macOS qualification](plans/macos-plan.md): CI coverage, Apple Silicon
    physical qualification, and release gates.
  - [Scope and invocation context](plans/scope-context-plan.md): shared project
    root resolution plus workspace and global lifecycle ownership.
  - [Context templates and LSP initialization options](plans/context-templates-plan.md):
    implemented explicit invocation-path materialization and arbitrary LSP
    initialization JSON.
  - [Capability descriptions](plans/capability-descriptions-plan.md): optional
    provider and MCP tool metadata for managed capability discovery.
  - [Managed skill generation](plans/managed-skill-generation-plan.md): explicit
    global and project installation of configuration-aware agent skills.
  - [Observed tool inventories](plans/observed-inventories-plan.md): scoped
    historical discovery, independent refresh outcomes and private persistence.
  - [Associated provider skills](plans/associated-skills-plan.md) covers explicit
    package acquisition, version constraints and retained managed publications.
  - [Command skill acquisition](plans/command-skill-acquisition-plan.md) covers
    selected noninteractive installers and staged package import.
  - [Automatic managed skill synchronization](plans/automatic-managed-skills-plan.md)
    covers registration, daemon adoption, selective retirement and trust withdrawal.
- [`notes/`](notes/) contains non-authoritative research, validation evidence,
  and working material. Nothing there becomes a product requirement without
  explicit promotion into an authoritative document.
