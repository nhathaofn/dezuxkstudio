---
name: review-checklist
description: Read-only audit of workspace drafts, subtitles, prompts, or documents against completeness, consistency, and factuality checks.
user-invocable: true
enabled: true
---

# Quality Review Checklist

1. **Completeness**: Read every referenced file directly (`workspace_read_file` / `workspace_read_document`) before judging it.
2. **Consistency**: Verify naming, tone, terminology, language, numbering/timings, headings, subtitle cue order, and Markdown links.
3. **Factuality & Traceability**: Flag unverified claims, `TODO`/`TBD` placeholders, and missing references; cite exact file paths and section headings or line ranges.
4. **Report Format**: Group findings into **Blockers**, **Improvements**, and **Verified OK** without editing files during a read-only pass.
