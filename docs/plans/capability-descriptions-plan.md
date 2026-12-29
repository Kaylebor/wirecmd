# Capability descriptions

Status: accepted configuration slice of the managed skills initiative.

Provider descriptions are optional literal strings on MCP, LSP and exec
definitions. An MCP definition can also contain `tool "NAME"` blocks, each
with one literal `description` child. The tool key is the case-sensitive
upstream name. Duplicate descriptions or tool keys in a source are invalid.
The [configuration reference](../configuration.md#capability-descriptions)
defines the syntax.

The strongest present description wins, with its source provenance. An empty
description clears the inherited text. Tool descriptions compose independently
by name. Existing configurations require no changes.

Metadata describes configured intent. It does not participate in provider
startup, configuration or execution fingerprints, authentication identity,
selector routing, tool schema validation or invocation. Existing live help
and discovery output remain authoritative for upstream capabilities. No
protocol changes, persistent metadata or generated artifacts are required for
this slice.

[Managed skill generation](managed-skill-generation-plan.md) consumes these
fields as configured metadata, retaining the distinction between declared and
observed tools. The [observed inventories plan](observed-inventories-plan.md)
defines precedence over historical upstream descriptions and live discovery.

Qualification covers literal parsing and rejection of annotations, duplicates
and malformed tool blocks, layered inheritance and clearing, provenance,
case-sensitive tool keys, and unchanged configuration and execution fingerprints.
