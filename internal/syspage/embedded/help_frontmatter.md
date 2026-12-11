+++
identifier = "help_frontmatter"

[wiki]
system = true
+++

#help #frontmatter

# {{.Title}}

Every wiki page starts with frontmatter: structured metadata written as TOML between `+++` fences at the top of the markdown file. The wiki uses frontmatter for identifiers, system flags, macro state, and any custom fields you add.

## What frontmatter looks like

```toml
+++
identifier = "help_frontmatter"

[wiki]
system = true
+++
```

Do not edit the `identifier` field unless you want to rename the page. The `[wiki]` block holds system keys like `system`.

## Editing frontmatter

You can edit frontmatter directly in the page editor, but most wiki features store their data in reserved `wiki.*` namespaces that are rejected by generic frontmatter writes. Use the dedicated service for each feature instead:

- Checklists — `ChecklistService` and [[help-macro-checklist]]
- Maps — `MapService` and [[help-macro-map]]
- Surveys — `SurveyService` and [[help-macro-survey]]
- Agent schedules / chat context — `AgentMetadataService` and [[help-scheduled-agents]]

## For Agents

Use `Frontmatter` for reading and writing generic frontmatter. It is exposed both as gRPC and as MCP tools (auto-generated from the proto).

### MCP Tools

| Tool | Purpose |
|---|---|
| `api_v1_Frontmatter_GetFrontmatter` | Read the structured frontmatter and canonical `version_hash` (excluding `identifier` and reserved namespaces) for a page. |
| `api_v1_Frontmatter_MergeFrontmatter` | Merge the supplied key/value tree into the existing frontmatter. |
| `api_v1_Frontmatter_PatchFrontmatter` | Atomically apply one or more targeted CRUD updates (`value`, `merge`, `append`, `remove`, `increment` with optional `min`/`max` clamps, `upsert`) on paths or matched array elements (e.g., `pantry.items[name=Olive Oil].status` or structured `path` + `match`), with optional `expected_version_hash` OCC. |
| `api_v1_Frontmatter_ReplaceFrontmatter` | Replace the entire frontmatter object. |
| `api_v1_Frontmatter_RemoveKeyAtPath` | Remove a key at a dotted or indexed path. |

### Reserved namespaces

- The top-level `agent`, `wiki`, `maps`, and `surveys` namespaces, plus the top-level `identifier` key, are rejected by `MergeFrontmatter`, `PatchFrontmatter`, `ReplaceFrontmatter`, and `RemoveKeyAtPath`. Use `AgentMetadataService`, `PageAppService`, `PageAppStateService`, `ChecklistService`, `MapService`, or `SurveyService` for their respective sub-trees.

## See Also

- [[help-mcp]] — MCP transport and service catalog
- [[help-macro-checklist]] — `ChecklistService` tool reference
- [[help-macro-map]] — `MapService` tool reference
- [[help-macro-survey]] — `SurveyService` tool reference
- [[help-scheduled-agents]] — `AgentMetadataService` schedules
