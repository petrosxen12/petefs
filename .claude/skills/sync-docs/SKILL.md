---
name: sync-docs
description: Use when code files in the pete_fs project have been changed and documentation needs to reflect those changes
---

# sync-docs

## Overview

After code changes land, assess their impact on README.md and CLAUDE.md, then make targeted updates. Only touch docs where something is actually wrong or missing — no cosmetic edits. Do not be afraid to delete or rewrite doc sections if they no longer match the code, but avoid adding new sections that duplicate existing content. The goal is to keep docs accurate and concise, not to expand them unnecessarily, also to keep docs and build files up to date with the actual code structure and behavior.

## Trigger for

- New source files added or removed
- New environment variables or CLI flags
- Changes to FUSE behavior, data flow, or architecture
- New observability components or patterns
- Changes to startup/mount logic or metadata/storage behavior

## Do NOT trigger for

- Pure test-only changes (no interface or behavior change)
- Doc-only edits (already updating the docs)
- Trivial internal renames with no observable effect

## Process

### 1. Identify what changed

```bash
git diff --name-only HEAD~1   # files changed in last commit
git diff --name-only           # unstaged changes
# or use the files edited in this session if no commit yet
```

### 1.5. Read the actual diff

```bash
git diff HEAD~1 -- <changed-file>   # see what actually changed
```

Do this before categorizing — don't guess from filenames alone.

### 2. Categorize the changes

| Change type | May affect |
|---|---|
| New/removed source file | CLAUDE.md (Architecture section) |
| New env var or CLI flag | README.md (env table), CLAUDE.md (env table) |
| New build/task command | README.md (commands section), CLAUDE.md (commands section) |
| Changed FUSE behavior / data flow | README.md (limitations), CLAUDE.md (architecture) |
| New observability component | README.md, CLAUDE.md |
| New metadata or storage behavior | CLAUDE.md (architecture) |
| Changed startup/mount logic | CLAUDE.md (main.go description) |

*Important:* If not in the above, ask the user that this is a new change type and how it should be handled before proceeding. Then update this skill to reference that new change type for next time.

### 3. Update each affected doc

#### README.md
- Public-facing. Covers: project purpose, build commands, env vars, architecture summary.
- Update env var table if vars were added/changed/removed.
- Update build/run commands if Taskfile changed.
- Keep architecture prose accurate but brief.

#### CLAUDE.md
- Developer guide. Covers: all task commands, env vars, per-file architecture descriptions, key patterns.
- Update the per-file bullet under **Architecture** if a file's role changed or a file was added/removed.
- Update env var table if vars changed.
- Update the **Key Patterns** section if new FUSE interfaces were implemented or patterns changed.

### 4. Verify

After edits, re-read each changed doc and confirm:
- No stale file names, env var names, or command names remain
- No contradictions between README.md and CLAUDE.md

## Common Mistakes

- Updating docs for trivial refactors that don't change behavior or interface — skip it
- Adding new sections to CLAUDE.md that duplicate README.md — keep them complementary
- Forgetting to check both README.md and CLAUDE.md env var tables when a variable is added
