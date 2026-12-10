# branchmem

Notes that belong to a git branch.

[![CI](https://github.com/blackmammoth/branchmem/actions/workflows/ci.yml/badge.svg)](https://github.com/blackmammoth/branchmem/actions/workflows/ci.yml)
[![release](https://img.shields.io/github/v/release/blackmammoth/branchmem)](https://github.com/blackmammoth/branchmem/releases/latest)
[![npm](https://img.shields.io/npm/v/branchmem)](https://www.npmjs.com/package/branchmem)
[![license](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

![bm note, bm todo and a commit, then bm view showing all three in the branch's notes](docs/demo.gif)

[Install](#install) · [Commands](#using-it) · [AI agents](#ai-agents) · [VS Code](#vs-code-extension) · [Sharing](#sharing-the-notes) · [Why not git notes?](#why-not-git-notes-or-a-file-in-the-repo)

I kept running into the same thing. I'd come back to a branch, or to a problem I had already solved once, and couldn't remember how I got to the solution. What did I try first? Why did I drop it? The commits only show what I ended up with.

So branchmem gives every branch its own markdown file. You write notes into it from the terminal while you work, and your commits and stashes get added to the same file on their own. Later you can read the whole thing back in the order it happened.

```sh
bm note "Tried Redis streams, dropped it. Ordering gets weird with consumer groups"
bm todo "Check migration rollback"
bm attach screenshot.png
git commit -m "Fix ordering in consumer"    # ends up in the notes too
bm view
```

Coding agents get the same file. After `bm skill add`, Claude Code, Codex, Cursor, Gemini CLI, Copilot and OpenCode read a branch's notes before they start on it and write down what they decide. [More on that below](#ai-agents).

`bm` is short for `branchmem`. Both are installed and do the same thing.

## Install

```sh
# macOS and Linux
curl -fsSL https://raw.githubusercontent.com/blackmammoth/branchmem/main/install.sh | sh

# Windows (PowerShell)
irm https://raw.githubusercontent.com/blackmammoth/branchmem/main/install.ps1 | iex

# or through a package manager
brew install --cask blackmammoth/tap/branchmem
scoop bucket add blackmammoth https://github.com/blackmammoth/scoop-bucket && scoop install branchmem
npm install -g branchmem
go install github.com/blackmammoth/branchmem/cmd/...@latest
```

There are .deb, .rpm and .apk packages on the [releases page](https://github.com/blackmammoth/branchmem/releases) as well. You need git 2.28 or newer.

There's nothing to set up after that. The first time you run a `bm` command in a repo it adds its git hooks there, and from then on commits and stashes are logged.

## Using it

```
bm note "text"             add a note (without text it opens your editor)
bm todo "text"             add a todo
bm attach file [caption]   attach a screenshot or any other file
bm attach --clipboard      attach the image you just copied
bm view                    browse the notes of all branches
bm view <branch>           open one branch
bm search redis timeout    search the notes of every branch
```

Running `bm` alone lists every command, and `bm view -h` (or any other command with `-h`) shows what that one can do.

A new branch doesn't start empty. The commits it already has are put in first (everything since it left your main branch, 50 at most).

### What gets logged without you doing anything

- every commit you make on the branch, cherry-picks and reverts included
- merge commits, but not fast-forwards (those are other people's commits arriving)
- `git stash`, with your `-m` message if you gave one

Some things I wanted to get right here.

- If you amend or rebase, the hashes in the notes are updated. Squashed commits end up as one entry.
- `git branch -m` takes the notes along to the new name.
- Deleting a branch doesn't delete its notes. The branch shows up as deleted in the viewer and you can still read everything.
- Commits that the notes mention are protected from `git gc`. You can still open their diff long after the branch was squash-merged and removed.

Stash pop and drop are not logged. Git doesn't report those in a way I could hook into.

## AI agents

Coding agents have the same problem I have, only worse. Every session starts from zero, so they will happily retry the thing I ruled out yesterday. Two commands help with that.

`bm context` prints the notes of the current branch as plain text, in a form that's meant to be read by an agent.

`bm skill add` installs a small skill. It tells the agent to read `bm context` when it starts working on a branch, and to write a note before it makes a decision that matters. The skill goes into `~/.claude/skills` for Claude Code and into `~/.agents/skills`, which is where Codex, Cursor, Gemini CLI, Copilot and OpenCode look.

A skill alone wasn't enough for me. Agents only open a skill when they think they need it, and for everyday coding they almost never did. In one of my repos it got opened in 2 of 39 sessions. So the same command also adds a few lines to the instructions file that each agent loads in every session (`~/.claude/CLAUDE.md`, `~/.codex/AGENTS.md`, `~/.config/opencode/AGENTS.md`, `~/.gemini/GEMINI.md`, `~/.copilot/copilot-instructions.md`). It only touches the ones for agents you have installed, keeps what's already in the file, and `bm skill remove` takes the lines out again. `bm skill` by itself tells you whether it's set up and lists the files it wrote.

Notes written by an agent are marked with ✨ so I can tell them apart from mine. That happens whenever `LLM=1` is set.

```sh
LLM=1 bm note "Went with advisory locks, SKIP LOCKED starved the workers"
```

<details>
<summary>There is an MCP server too, if you'd rather use that than a skill</summary>

```sh
claude mcp add --scope user branchmem -- bm mcp
codex mcp add branchmem -- bm mcp
gemini mcp add --scope user branchmem bm mcp
opencode mcp add branchmem --global -- bm mcp
```

For Cursor, put this into `~/.cursor/mcp.json`.

```json
{ "mcpServers": { "branchmem": { "command": "bm", "args": ["mcp"] } } }
```

</details>

## The viewer

`bm view` shows the list of branches. Start typing to filter it, enter opens a branch. Newest entries are on top, like in `git log`.

Inside a branch you have these keys.

| key | what it does |
|---|---|
| enter | opens the diff of a commit or stash, or the file of an attachment |
| space | ticks a todo off, or unticks it |
| t | shows only the todos |
| / | search |
| e | opens the notes file in your editor |
| esc | back |

Clicking a commit hash with the mouse works too.

Diffs open in VS Code (Cursor, Windsurf and VSCodium work as well), in the window you're in. With the [extension](#vs-code-extension) installed you get all changed files in one diff view. Without it every file gets its own tab, or you get a single patch file if the commit touches more than 10 files. If there's no editor at all, the diff is shown in the terminal.

For scripts there's `bm view <branch> --full`, which prints everything. `--reverse` puts the oldest first, `--todos` prints only the todos and `--json` gives you JSON. When the output is piped, `bm view` prints plain text by itself.

## VS Code extension

<img src="docs/sidebar.png" width="400" alt="The Branch Memory sidebar: notes, todos with checkboxes, commits and a stash of one branch">

There's a sidebar for VS Code in [`editors/vscode`](editors/vscode). It shows the notes of the branch you're on, lets you add notes and todos, and opens all changes of a commit in one diff view when you click it. A Branches section lists every branch that has notes, and clicking one shows its notes without checking it out. The `...` menu has "Set Up AI Agents", which does the same as `bm skill add`. If you install the extension before `bm`, the sidebar offers to install it for you.

It's on the [Marketplace](https://marketplace.visualstudio.com/items?itemName=blackmammoth.branchmem) as "Branch Memory". Or install it from a terminal.

```sh
code --install-extension blackmammoth.branchmem
```

<details>
<summary>Cursor, Windsurf and VSCodium don't use that Marketplace. For those, build the file yourself</summary>

```sh
cd editors/vscode
npm install && npm run package
cursor --install-extension branchmem-*.vsix
```

</details>

## The file

It's plain markdown, one file per branch, in `.git/branchmem/notes/`. You can open it and edit it by hand.

```markdown
# feature/redis-consumer

- [9:43 am, July 4, 2026] Tried Redis streams, abandoned because ordering got weird
- [ ] [9:44 am, July 4, 2026] Check migration rollback
- [9:50 am, July 4, 2026] `<a1b2c3d>` Fix ordering in consumer
- [9:52 am, July 4, 2026] `<<e4f5a6b>>` try advisory locks
- [9:55 am, July 4, 2026] ![login page broken](redis-consumer.assets/2026-07-04-0955-screenshot.png)
- [9:58 am, July 4, 2026] ✨ Switched to advisory locks, SKIP LOCKED starved the workers
```

`<hash>` is a commit and `<<hash>>` is a stash. ✨ means an AI agent wrote that line, more on that below. Whatever else you type into the file is left alone.

If you don't want the dates, run `bm config date off`.

Because the files are inside `.git` they don't show up in `git status`, they can't cause merge conflicts, and all worktrees of a repo see the same notes. The downside is that they stay on your machine, unless you turn on tracking.

## Sharing the notes

```sh
bm track
```

After this the notes are also committed to a separate branch called `branchmem`, and that branch is pushed whenever you `git push`. (The very first push to an empty repo only sends your code, so that `main` stays the default branch. The notes follow with the next push.) When you pull, other people's notes are merged into yours. Entries only ever get appended, so there is nothing to conflict on. None of this touches your working tree or your index.

On GitHub the branch has a README that lists the branches with notes, and a `notes/` folder with the files. You never have to check it out.

`bm untrack` turns it off again.

## Notes in pull requests

```sh
bm pr            # prints the branch's notes as a collapsible markdown block
bm pr --update   # puts that block into the PR description (needs the gh cli)
```

If the notes are tracked, a workflow can do this for every PR.

```yaml
# .github/workflows/decision-log.yml
on: pull_request
permissions:
  contents: read
  pull-requests: write
jobs:
  decision-log:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: blackmammoth/branchmem@v0
```

## Why not git notes, or a file in the repo?

**Better commit messages.** A commit message says what changed. What I forget is the stuff that never made it into a commit, like the approach I spent two hours on and threw away, or why the obvious fix was wrong. There is no commit to write that on.

**git notes.** They hang off a commit, and I want to write things down before there is one. Often there never is one. They also get left behind by a rebase unless you set `notes.rewriteRef`, and git doesn't push or fetch them unless you tell it to.

**A NOTES.md next to the code.** That was my first idea. It doesn't work well. The file changes after every commit, so the tree is always dirty. A dirty file blocks `git switch`. `git stash` takes your notes with it. And they show up in every PR diff. Keeping the files inside `.git`, and sharing them through a separate branch, has none of these problems.

**The PR description.** That gets written at the end, from memory, and my memory was the problem. `bm pr` builds it from the notes instead.

**The agent's own memory.** Every agent has its own and the others can't read it. As far as I've seen it's kept per project and not per branch, so what went wrong on one branch follows the agent into all the others. A markdown file per branch is something every agent can read, and so can I.

## Good to know

- It runs on Linux, macOS and Windows (with Git for Windows).
- Hooks you already have are kept. branchmem only adds a small block of its own to them. If your hooks are managed by husky or something similar, it leaves them alone and prints the line you have to add yourself.
- A failing hook never blocks a commit or a push. Errors are written to `.git/branchmem/hook-errors.log`.
- `bm search --all` searches every repo you've used bm in, not only the current one.
- To remove it from a repo, run `bm uninstall`. Add `--delete-notes` if the notes should go as well.

## Development

```sh
make test
```

This runs the unit tests and an end-to-end suite that works against real git repos.

## What else I work on

branchmem is a side project. Most of my time goes into [CloudCLI](https://github.com/siteboon/claudecodeui), an open source web UI for Claude Code, Codex, Cursor CLI and OpenCode, so you can run and follow your coding agents from a browser or your phone.

I'm also building [FacetDB](https://github.com/facet-db/facetdb). You write a question about your data once, and every row of the table gets a stored answer with a probability. The answers it isn't sure about go to a person to review.

## License

MIT
