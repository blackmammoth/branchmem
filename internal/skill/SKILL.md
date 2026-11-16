---
name: branchmem
description: "Read and record reasoning in the git branch's memory. Use when starting work on a branch, and before an important step: choosing between approaches, abandoning one, finding a root cause, or leaving follow-up work."
---
When you start working on a branch, read what was already tried, decided and abandoned:

    bm context

Don't repeat an approach the memory says failed, unless you know why it will work now.

Before an important step, add one note with the decision and why:

    LLM=1 bm note "Chose advisory locks over SKIP LOCKED: SKIP LOCKED starved workers under load"

For follow-up work you won't do now:

    LLM=1 bm todo "Check migration rollback on staging"

LLM=1 marks the entry as written by an agent. In PowerShell, set it first:

    $env:LLM=1; bm note "Chose advisory locks over SKIP LOCKED: SKIP LOCKED starved workers under load"

- Always set LLM=1 for bm note and bm todo.
- One or two sentences. Skip routine steps.
- Never edit the notes files directly.
