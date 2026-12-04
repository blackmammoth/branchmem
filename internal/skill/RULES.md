## Branch notes (bm)

This machine keeps notes per git branch with `bm`. Whenever you work in a git repository:

- Before you start on a task, run `bm context` and read what was already tried and decided on this branch.
- Before every `git commit`, and whenever you choose an approach, drop one or find a root cause, run `LLM=1 bm note "what you decided and why"`. One or two sentences.
- For follow-up work you won't do now, run `LLM=1 bm todo "the task"`.

In PowerShell write `$env:LLM=1; bm note "..."`. Don't edit the notes files by hand. If `bm` isn't installed or you're not in a git repository, skip all of this.
