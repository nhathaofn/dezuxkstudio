---
name: brief-structuring
description: Turn raw notes, documents, or ideas into a clean structured Markdown brief inside the trusted workspace.
user-invocable: true
enabled: true
---

# Brief Structuring

1. **Gather real inputs first** via `workspace_list_files`, `workspace_read_file`, `workspace_read_document`, or `workspace_search_text`. Never invent quotes, dates, metrics, or paths.
2. **Use 4 concise sections**:
   - `# Title & Objective` — 1-2 sentence goal and audience.
   - `## Key Inputs` — verified facts, assets, and references.
   - `## Structured Outline` — numbered sections/scenes with key takeaways.
   - `## Open Questions & Next Actions` — concrete gaps needing user decision.
3. **Save** into the trusted workspace with `workspace_write_file` / `workspace_edit_file` when requested (plain Markdown, no programming code fences).
