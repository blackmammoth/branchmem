import * as vscode from "vscode";
import { execFile } from "child_process";
import { promises as fs, watch as fsWatch, FSWatcher } from "fs";
import * as os from "os";
import * as path from "path";
import { randomUUID } from "crypto";

// just the parts of the builtin git extension's API that we use

interface GitRepository {
  rootUri: vscode.Uri;
  state: { HEAD?: { name?: string; commit?: string }; onDidChange: vscode.Event<void> };
}
interface GitAPI {
  state: "uninitialized" | "initialized";
  onDidChangeState: vscode.Event<string>;
  repositories: GitRepository[];
  onDidOpenRepository: vscode.Event<GitRepository>;
  getRepository(uri: vscode.Uri): GitRepository | null;
  openRepository?(root: vscode.Uri): Promise<GitRepository | null>;
  toGitUri(uri: vscode.Uri, ref: string): vscode.Uri;
}

// what "bm view --json" prints

interface Entry {
  kind: "note" | "todo" | "commit" | "stash" | "image" | "file";
  text: string;
  time?: string;
  ai?: boolean;
  done?: boolean;
  hash?: string;
  path?: string;
  line: number;
}
interface BranchRow {
  name: string;
  current?: boolean;
  deleted?: boolean;
  entries: number;
  openTodos: number;
}
interface BranchMemory {
  branch: string;
  file: string;
  entries: Entry[];
}

const EMPTY_TREE = "4b825dc642cb6eb9a060e54bf8d69288fbee4904";

function run(file: string, args: string[], cwd: string): Promise<string> {
  return new Promise((resolve, reject) => {
    execFile(file, args, { cwd, maxBuffer: 64 * 1024 * 1024, windowsHide: true }, (err, stdout, stderr) => {
      if (err) {
        const msg = (stderr || "").toString().trim().replace(/^✗ /, "");
        reject(Object.assign(new Error(msg || err.message), { code: (err as NodeJS.ErrnoException).code }));
      } else {
        resolve(stdout.toString());
      }
    });
  });
}

class Memory {
  private bmPath = "bm";
  constructor(private git: GitAPI) {}

  configure() {
    this.bmPath = vscode.workspace.getConfiguration("branchmem").get<string>("path") || "bm";
  }

  repo(): GitRepository | undefined {
    const doc = vscode.window.activeTextEditor?.document;
    if (doc && doc.uri.scheme === "file") {
      const r = this.git.getRepository(doc.uri);
      if (r) return r;
    }
    return this.git.repositories[0];
  }

  async bm(args: string[]): Promise<string> {
    const repo = this.repo();
    if (!repo) throw new Error("Open a folder with a git repository first.");
    return this.exec(args, repo.rootUri.fsPath);
  }

  // for the commands that aren't about a repo, like "bm skill"
  bmAnywhere(args: string[]): Promise<string> {
    return this.exec(args, this.repo()?.rootUri.fsPath ?? os.homedir());
  }

  private async exec(args: string[], cwd: string): Promise<string> {
    try {
      return await run(this.bmPath, args, cwd);
    } catch (e) {
      const code = (e as { code?: string }).code;
      if (process.platform === "win32" && this.bmPath === "bm" && (code === "ENOENT" || code === "EINVAL")) {
        return run("bm.exe", args, cwd);
      }
      throw e;
    }
  }

  gitReady(): boolean {
    return this.git.state === "initialized";
  }

  gitRun(args: string[]): Promise<string> {
    const repo = this.repo();
    if (!repo) return Promise.reject(new Error("No git repository."));
    return run("git", args, repo.rootUri.fsPath);
  }

  head(): string | undefined {
    return this.repo()?.state.HEAD?.name;
  }

  async load(branch: string | undefined): Promise<BranchMemory | undefined> {
    if (!this.repo() || !branch) return undefined;
    return JSON.parse(await this.bm(["view", branch, "--json"])) as BranchMemory;
  }

  async branches(): Promise<BranchRow[]> {
    if (!this.repo()) return [];
    return (JSON.parse(await this.bm(["view", "--json"])) as { branches: BranchRow[] }).branches;
  }

  toGitUri(uri: vscode.Uri, ref: string) {
    return this.git.toGitUri(uri, ref);
  }
}

type Node = { day: string; index: number; entries: Entry[] } | { entry: Entry };

// todos get a checkbox instead of an icon
const ICONS: Record<Entry["kind"], string> = {
  note: "note",
  todo: "checklist",
  commit: "git-commit",
  stash: "archive",
  image: "file-media",
  file: "file",
};

function dayLabel(d: Date): string {
  const today = new Date();
  const yesterday = new Date(today.getFullYear(), today.getMonth(), today.getDate() - 1);
  const same = (a: Date, b: Date) =>
    a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate();
  if (same(d, today)) return "Today";
  if (same(d, yesterday)) return "Yesterday";
  return d.toLocaleDateString(undefined, { year: "numeric", month: "long", day: "numeric" });
}

function timeLabel(d: Date): string {
  return d.toLocaleTimeString(undefined, { hour: "numeric", minute: "2-digit" }).toLowerCase();
}

class MemoryTree implements vscode.TreeDataProvider<Node> {
  private changed = new vscode.EventEmitter<Node | undefined>();
  readonly onDidChangeTreeData = this.changed.event;
  current?: BranchMemory;
  state: ViewState = "loading";
  onLoad: (branch: string | undefined) => void = () => {};
  onState: (state: ViewState, problem?: string) => void = () => {};
  onRefresh: () => void = () => {};
  todosOnly = false;
  // branch picked in the Branches section. undefined = follow the checkout
  pinned?: string;
  private timer?: NodeJS.Timeout;

  constructor(private memory: Memory) {}

  // shown is the branch whose notes are on screen.
  shown(): string | undefined {
    return this.pinned ?? this.memory.head();
  }

  refresh() {
    clearTimeout(this.timer);
    this.timer = setTimeout(() => {
      this.changed.fire(undefined);
      this.onRefresh();
    }, 150);
  }

  async getChildren(node?: Node): Promise<Node[]> {
    if (node) return "day" in node ? node.entries.map((entry) => ({ entry })) : [];
    // Each of these has its own text in the empty view (viewsWelcome in
    // package.json) that says what to do next.
    const nothing = (state: ViewState, problem?: string): Node[] => {
      this.state = state;
      this.current = undefined;
      this.onState(state, problem);
      this.onLoad(undefined);
      return [];
    };
    if (!this.memory.repo()) {
      if (!this.memory.gitReady()) return nothing("loading");
      return nothing(vscode.workspace.workspaceFolders?.length ? "noRepo" : "noFolder");
    }
    const head = this.memory.head();
    if (this.pinned === head) this.pinned = undefined;
    if (!this.pinned && !head) return nothing("detached");
    // the notes branch has no notes of its own
    if (!this.pinned && head === NOTES_BRANCH) return nothing("notesBranch");
    let mem: BranchMemory | undefined;
    try {
      mem = await this.memory.load(this.shown());
    } catch (e) {
      const code = (e as { code?: string }).code;
      if (code === "ENOENT" || code === "EINVAL") return nothing("missing");
      return nothing("error", (e as Error).message);
    }
    this.state = "ready";
    this.onState("ready");
    this.current = mem;
    this.onLoad(this.shown());
    if (!mem || mem.entries.length === 0) return [];
    const entries = this.todosOnly ? mem.entries.filter((e) => e.kind === "todo") : mem.entries;
    // newest first, grouped by day. Entries without a date go with the one above.
    const groups: { day: string; index: number; entries: Entry[] }[] = [];
    let day = "";
    for (const entry of [...entries].reverse()) {
      if (entry.time) day = dayLabel(new Date(entry.time));
      const label = day || "Notes";
      if (!groups.length || groups[groups.length - 1].day !== label) groups.push({ day: label, index: groups.length, entries: [] });
      groups[groups.length - 1].entries.push(entry);
    }
    return groups;
  }

  getTreeItem(node: Node): vscode.TreeItem {
    // Without ids VS Code makes up new handles on every refresh, and a click on
    // a row from just before the refresh reaches the command as undefined.
    const branch = this.current?.branch ?? "";
    if ("day" in node) {
      const item = new vscode.TreeItem(node.day, vscode.TreeItemCollapsibleState.Expanded);
      item.id = `day:${branch}:${node.index}:${node.day}`; // the same day can come up twice if the file was edited by hand
      item.contextValue = "day";
      return item;
    }
    const e = node.entry;
    const first = e.text.split("\n")[0] || (e.kind === "stash" ? "stash" : "");
    const item = new vscode.TreeItem((e.ai ? "✨ " : "") + first);
    item.id = `entry:${branch}:${e.line}`; // lines don't move, notes only get appended
    const when = e.time ? timeLabel(new Date(e.time)) : "";
    item.description = [e.hash, when].filter(Boolean).join(" · ");
    if (e.kind === "todo") {
      item.checkboxState = {
        state: e.done ? vscode.TreeItemCheckboxState.Checked : vscode.TreeItemCheckboxState.Unchecked,
        tooltip: e.done ? "Done. Untick to reopen it" : "Tick when it's done",
      };
    } else {
      item.iconPath = new vscode.ThemeIcon(ICONS[e.kind]);
    }
    item.contextValue = e.kind === "todo" ? (e.done ? "todo-done" : "todo") : e.kind;
    const tip = new vscode.MarkdownString();
    if (e.time) tip.appendMarkdown(`*${new Date(e.time).toLocaleString()}*\n\n`);
    if (e.hash) tip.appendMarkdown(`\`${e.hash}\` `);
    tip.appendText(e.text);
    if (e.ai) tip.appendMarkdown("\n\n_Written by an AI agent_");
    item.tooltip = tip;
    item.command = { command: "branchmem.open", title: "Open", arguments: [e] };
    return item;
  }
}

// BranchTree is the Branches section: every branch that has notes. Clicking
// one shows its notes above without checking it out.
class BranchTree implements vscode.TreeDataProvider<BranchRow> {
  private changed = new vscode.EventEmitter<BranchRow | undefined>();
  readonly onDidChangeTreeData = this.changed.event;

  constructor(private memory: Memory, private tree: MemoryTree) {}

  refresh() {
    this.changed.fire(undefined);
  }

  async getChildren(row?: BranchRow): Promise<BranchRow[]> {
    if (row) return [];
    try {
      return await this.memory.branches();
    } catch {
      return []; // the notes view already says what's wrong
    }
  }

  getTreeItem(b: BranchRow): vscode.TreeItem {
    const shown = this.tree.shown() === b.name;
    const item = new vscode.TreeItem(b.name);
    item.id = `branch:${b.name}`;
    const parts: string[] = [];
    if (b.current) parts.push("current");
    if (b.deleted) parts.push("deleted");
    parts.push(b.entries === 0 ? "no notes yet" : b.entries === 1 ? "1 entry" : `${b.entries} entries`);
    if (b.openTodos > 0) parts.push(b.openTodos === 1 ? "1 todo" : `${b.openTodos} todos`);
    item.description = parts.join(" · ");
    item.iconPath = new vscode.ThemeIcon(shown ? "eye" : "git-branch");
    item.tooltip = shown ? `Showing the notes of ${b.name}` : `Show the notes of ${b.name}`;
    item.command = { command: "branchmem.showBranch", title: "Show Notes", arguments: [b.name] };
    return item;
  }
}

// where "bm track" keeps the notes
const NOTES_BRANCH = "branchmem";

// What the notes view is showing. Everything but "ready" is an empty view
// with a text that says what to do about it.
type ViewState = "loading" | "noFolder" | "noRepo" | "detached" | "notesBranch" | "missing" | "error" | "ready";

async function openDiff(memory: Memory, e: Entry) {
  const repo = memory.repo();
  if (!repo || !e.hash) return;
  const title = `${e.kind === "stash" ? "stash " : ""}${e.hash} ${e.text}`.trim();
  return openCommit(memory, repo.rootUri, e.hash, title);
}

// openCommit opens everything a commit changed in one multi-file diff,
// compared to its first parent. Works for stashes too.
async function openCommit(memory: Memory, root: vscode.Uri, hash: string, title: string) {
  const git = (args: string[]) => run("git", args, root.fsPath);
  let full: string;
  try {
    full = (await git(["rev-parse", "--verify", "-q", `${hash}^{commit}`])).trim();
  } catch {
    vscode.window.showWarningMessage(`${hash.slice(0, 7)} no longer exists in this repo.`);
    return;
  }
  let base = EMPTY_TREE;
  try {
    base = (await git(["rev-parse", "--verify", "-q", `${full}^1`])).trim();
  } catch {
    /* root commit, nothing to compare against */
  }
  const raw = await git(["diff", "--name-status", "-z", "-M", "--no-ext-diff", base, full]);
  const f = raw.split("\0").filter((s, i, a) => s !== "" || i < a.length - 1);
  const resources: [vscode.Uri, vscode.Uri, vscode.Uri][] = [];
  for (let i = 0; i < f.length; ) {
    const status = f[i];
    if (!status) {
      i++;
      continue;
    }
    const renamed = status[0] === "R" || status[0] === "C";
    const before = f[i + 1];
    const after = renamed ? f[i + 2] : f[i + 1];
    i += renamed ? 3 : 2;
    if (!before || !after) break;
    const afterUri = vscode.Uri.joinPath(root, after);
    const beforeUri = vscode.Uri.joinPath(root, before);
    resources.push([afterUri, memory.toGitUri(beforeUri, base), memory.toGitUri(afterUri, full)]);
  }
  if (!resources.length) {
    vscode.window.showInformationMessage(`${hash.slice(0, 7)} has no file changes.`);
    return;
  }
  try {
    await vscode.commands.executeCommand("vscode.changes", title, resources);
  } catch {
    for (const [uri, left, right] of resources) {
      await vscode.commands.executeCommand("vscode.diff", left, right, `${vscode.workspace.asRelativePath(uri)} (${hash.slice(0, 7)})`);
    }
  }
}

// Diffs asked for from the terminal.
//
// The multi-file diff view can't be opened from the command line, so "bm view"
// drops a request file into <git dir>/branchmem/cache/requests and waits a
// moment for an extension to claim it by renaming it. If nobody does, bm opens
// plain diff tabs itself. Requests carry BRANCHMEM_WINDOW, which we set for
// this window's terminals, so the diff opens in the window bm was run from.

interface DiffRequest {
  repo: string;
  hash: string;
  window?: string;
  time?: number;
}

class DiffRequests {
  private watchers = new Map<string, { watcher?: FSWatcher; ino: number }>();
  private waiting = new Set<string>();
  private timer?: NodeJS.Timeout;

  constructor(
    private memory: Memory,
    private git: GitAPI,
    private windowId: string,
    private log: vscode.LogOutputChannel
  ) {}

  async watchRepo(repo: GitRepository) {
    const root = repo.rootUri.fsPath;
    let common: string;
    try {
      common = (await run("git", ["rev-parse", "--git-common-dir"], root)).trim();
    } catch {
      return;
    }
    if (!path.isAbsolute(common)) common = path.join(root, common);
    const dir = path.join(common, "branchmem", "cache", "requests");
    if (this.watchers.has(dir)) return;
    await this.watch(dir);
    this.timer ??= setInterval(() => this.checkWatchers(), 3000);
  }

  private async watch(dir: string) {
    try {
      await fs.mkdir(dir, { recursive: true });
      const ino = (await fs.stat(dir)).ino;
      const watcher = fsWatch(dir, () => this.scan(dir));
      watcher.on("error", () => this.checkWatchers());
      this.watchers.set(dir, { watcher, ino });
      this.log.info(`Watching ${dir}`);
    } catch (e) {
      this.log.warn(`Can't watch ${dir}: ${(e as Error).message}`);
      return;
    }
    this.scan(dir);
  }

  // A watcher keeps pointing at the folder it was started on. If that folder
  // gets deleted and made again (old bm versions cleaned it up after a week,
  // "bm uninstall --delete-notes" removes it too) the watcher goes quiet for
  // good. So check now and then that we're still watching the real one.
  private async checkWatchers() {
    for (const [dir, w] of [...this.watchers]) {
      const ino = await fs.stat(dir).then((s) => s.ino, () => -1);
      if (ino === w.ino) continue;
      w.watcher?.close();
      if (ino === -1) {
        // gone for now, don't recreate it behind an uninstall
        this.watchers.set(dir, { ino });
        continue;
      }
      this.log.info(`${dir} was replaced, watching it again`);
      await this.watch(dir);
    }
  }

  private async scan(dir: string) {
    const names = await fs.readdir(dir).catch(() => [] as string[]);
    for (const name of names) {
      if (name.endsWith(".json")) this.consider(path.join(dir, name));
    }
  }

  private async consider(file: string) {
    if (this.waiting.has(file)) return;
    let req: DiffRequest;
    try {
      req = JSON.parse(await fs.readFile(file, "utf8"));
    } catch {
      return; // someone else got it, or bm gave up
    }
    if (req.window && req.window !== this.windowId) {
      // it's for another window, only take it if that one doesn't
      this.waiting.add(file);
      setTimeout(() => {
        this.waiting.delete(file);
        this.claim(file, req);
      }, 400);
      return;
    }
    this.claim(file, req);
  }

  private async claim(file: string, req: DiffRequest) {
    try {
      await fs.rename(file, file + ".taken");
    } catch {
      return; // lost the race
    }
    fs.unlink(file + ".taken").catch(() => {});
    if (!req.repo || !/^[0-9a-f]{4,64}$/i.test(req.hash || "")) return;
    if (req.time && Date.now() - req.time > 10_000) return; // stale
    this.log.info(`Opening ${req.hash.slice(0, 7)} in ${req.repo}`);
    const root = vscode.Uri.file(req.repo);
    // git: uris only work for repos the git extension has opened
    if (!this.git.getRepository(root) && this.git.openRepository) await this.git.openRepository(root);
    let title = req.hash.slice(0, 7);
    try {
      title = (await run("git", ["log", "-1", "--format=%h %s", req.hash], req.repo)).trim();
    } catch {
      /* openCommit complains if the commit is gone */
    }
    try {
      await openCommit(this.memory, root, req.hash, title);
    } catch (e) {
      this.log.error(`Couldn't open ${req.hash.slice(0, 7)}: ${(e as Error).message}`);
      vscode.window.showErrorMessage(`Branch Memory: couldn't open ${req.hash.slice(0, 7)}.`);
    }
  }

  dispose() {
    clearInterval(this.timer);
    for (const w of this.watchers.values()) w.watcher?.close();
    this.watchers.clear();
  }
}

async function openEntry(memory: Memory, tree: MemoryTree, e: Entry) {
  if (e.kind === "commit" || e.kind === "stash") return openDiff(memory, e);
  if ((e.kind === "image" || e.kind === "file") && e.path) {
    return vscode.commands.executeCommand("vscode.open", vscode.Uri.file(e.path));
  }
  return revealInFile(tree, e);
}

function entryOf(view: vscode.TreeView<Node>, arg?: Node | Entry): Entry | undefined {
  // normally we get the clicked row, fall back to the selection just in case
  const node = arg ?? view.selection[0];
  if (!node || "day" in node) return undefined;
  return "entry" in node ? node.entry : node;
}

// setTodo ticks a todo or unticks it. done undefined flips it.
async function setTodo(tree: MemoryTree, e: Entry | undefined, done?: boolean) {
  const file = tree.current?.file;
  if (!file || !e || e.kind !== "todo") return;
  const text = await fs.readFile(file, "utf8");
  const lines = text.split("\n");
  const line = lines[e.line] ?? "";
  const next = line.replace(/^- \[( |x|X)\]/, (_m, mark: string) => ((done ?? mark === " ") ? "- [x]" : "- [ ]"));
  if (next !== line) {
    lines[e.line] = next;
    await fs.writeFile(file, lines.join("\n"), "utf8");
  }
  tree.refresh();
}

async function revealInFile(tree: MemoryTree, e: Entry | undefined) {
  const file = tree.current?.file;
  if (!file || !e) return;
  const doc = await vscode.workspace.openTextDocument(vscode.Uri.file(file));
  const pos = new vscode.Position(e.line, 0);
  await vscode.window.showTextDocument(doc, { selection: new vscode.Range(pos, pos), preview: true });
}

async function copy(text: string | undefined, what: string) {
  if (!text) return;
  await vscode.env.clipboard.writeText(text);
  vscode.window.setStatusBarMessage(`$(check) ${what} copied`, 2000);
}

async function add(memory: Memory, tree: MemoryTree, kind: "note" | "todo") {
  const branch = memory.repo()?.state.HEAD?.name;
  if (!branch) {
    vscode.window.showWarningMessage("Switch to a branch first: notes belong to a branch.");
    return;
  }
  const text = await vscode.window.showInputBox({
    title: kind === "note" ? `Note for ${branch}` : `Todo for ${branch}`,
    prompt: kind === "note" ? "What did you decide, try or learn, and why?" : "What needs doing later?",
    ignoreFocusOut: true,
  });
  if (!text?.trim()) return;
  try {
    await memory.bm([kind, text.trim()]);
    vscode.window.setStatusBarMessage(`$(check) ${kind === "note" ? "Note" : "Todo"} added to ${branch}`, 3000);
    tree.pinned = undefined; // notes go to the checked-out branch, show that one
  } catch (e) {
    vscode.window.showErrorMessage((e as Error).message);
  }
  tree.refresh();
}

async function attachClipboard(memory: Memory, tree: MemoryTree) {
  const caption = await vscode.window.showInputBox({
    title: "Attach the clipboard image",
    prompt: "Caption (optional)",
    ignoreFocusOut: true,
  });
  if (caption === undefined) return;
  const args = ["attach", "--clipboard"];
  if (caption.trim()) args.push(caption.trim());
  try {
    await memory.bm(args);
    vscode.window.setStatusBarMessage("$(check) Screenshot attached", 3000);
  } catch (e) {
    vscode.window.showErrorMessage((e as Error).message);
  }
  tree.refresh();
}

// The agents part: "bm skill add" teaches Claude Code, Codex and the others
// to read a branch's notes and to write their own. It's a machine-wide
// setting, not one of this repo.

const AGENTS = "Claude Code, Codex, Cursor, Gemini CLI, GitHub Copilot and OpenCode";

async function agentsInstalled(memory: Memory): Promise<boolean> {
  try {
    return !!(JSON.parse(await memory.bmAnywhere(["skill", "--json"])) as { installed?: boolean }).installed;
  } catch {
    return false; // no bm, or one from before "bm skill" could say
  }
}

async function agentsSetup(memory: Memory, log: vscode.LogOutputChannel): Promise<boolean> {
  const go = "Set Up";
  const pick = await vscode.window.showInformationMessage(
    "Let your AI coding agents use Branch Memory?",
    {
      modal: true,
      detail:
        `${AGENTS} will read a branch's notes before they start working, and write down what they decide as they go. Their notes are marked ✨.\n\n` +
        "This adds a small skill and a few lines of instructions to the agents' own settings in your home folder. You can turn it off again from the same menu.",
    },
    go
  );
  if (pick !== go) return false;
  try {
    const out = await memory.bmAnywhere(["skill", "add"]);
    log.info(out.trim());
    vscode.window
      .showInformationMessage("AI agents are set up. Open a new agent session for it to take effect.", "Show What Changed")
      .then((p) => p && log.show());
    return true;
  } catch (e) {
    vscode.window.showErrorMessage(`Couldn't set up AI agents: ${(e as Error).message}`);
    return false;
  }
}

async function agentsRemove(memory: Memory, log: vscode.LogOutputChannel): Promise<boolean> {
  const go = "Turn Off";
  const pick = await vscode.window.showWarningMessage(
    "Stop AI agents from using Branch Memory?",
    {
      modal: true,
      detail: "This removes the skill and the instructions that were added for them. The notes they already wrote stay where they are.",
    },
    go
  );
  if (pick !== go) return false;
  try {
    log.info((await memory.bmAnywhere(["skill", "remove"])).trim());
    vscode.window.showInformationMessage("AI agents no longer read or write notes.");
    return true;
  } catch (e) {
    vscode.window.showErrorMessage(`Couldn't turn it off: ${(e as Error).message}`);
    return false;
  }
}

// install offers the ways to get bm that fit this machine and runs the one
// that was picked in a terminal, where its output can be seen.
async function install(): Promise<boolean> {
  const win = process.platform === "win32";
  const raw = "https://raw.githubusercontent.com/blackmammoth/branchmem/main";
  const ways: (vscode.QuickPickItem & { run?: string })[] = [
    win
      ? { label: "Install script", description: "PowerShell", run: `irm ${raw}/install.ps1 | iex` }
      : { label: "Install script", description: "puts bm in ~/.local/bin", run: `curl -fsSL ${raw}/install.sh | sh` },
    { label: "npm", run: "npm install -g branchmem" },
    win
      ? { label: "Scoop", run: "scoop bucket add blackmammoth https://github.com/blackmammoth/scoop-bucket; scoop install branchmem" }
      : { label: "Homebrew", run: "brew install --cask blackmammoth/tap/branchmem" },
    { label: "Other ways", description: "opens the install guide" },
  ];
  for (const w of ways) if (w.run) w.detail = w.run;
  const pick = await vscode.window.showQuickPick(ways, {
    title: "Install bm",
    placeHolder: "The command runs in a terminal here, so you can see what it does",
  });
  if (!pick) return false;
  if (!pick.run) {
    vscode.env.openExternal(vscode.Uri.parse("https://github.com/blackmammoth/branchmem#install"));
    return false;
  }
  const term = vscode.window.createTerminal("Install bm");
  term.show();
  term.sendText(pick.run);
  return true;
}

export async function activate(ctx: vscode.ExtensionContext) {
  const ext = vscode.extensions.getExtension("vscode.git");
  if (!ext) return;
  const gitExt = ext.isActive ? ext.exports : await ext.activate();
  const git: GitAPI = gitExt.getAPI(1);
  const memory = new Memory(git);
  memory.configure();
  const log = vscode.window.createOutputChannel("Branch Memory", { log: true });
  const tree = new MemoryTree(memory);
  // manual: ticking a todo shouldn't tick anything else
  const view = vscode.window.createTreeView("branchmem.memory", { treeDataProvider: tree, manageCheckboxStateManually: true });
  const branches = new BranchTree(memory, tree);
  const branchView = vscode.window.createTreeView("branchmem.branches", { treeDataProvider: branches });
  const context = (key: string, value: unknown) => vscode.commands.executeCommand("setContext", `branchmem.${key}`, value);
  tree.onRefresh = () => branches.refresh();
  tree.onLoad = (branch) => {
    const parts = branch ? [branch] : [];
    if (branch && tree.pinned) parts.push("not checked out");
    if (branch && tree.todosOnly) parts.push("todos only");
    view.description = parts.join(" · ");
    context("pinned", !!tree.pinned);
  };
  tree.onState = (state, problem) => {
    context("state", state);
    view.message = state === "error" ? `Couldn't read the notes: ${problem}` : undefined;
    if (state === "error") log.error(problem ?? "");
  };
  const showBranch = (name?: string) => {
    tree.pinned = name && name !== memory.head() ? name : undefined;
    tree.refresh();
  };
  const setTodosOnly = (on: boolean) => {
    tree.todosOnly = on;
    ctx.workspaceState.update("branchmem.todosOnly", on);
    context("todosOnly", on);
    tree.refresh();
  };
  setTodosOnly(ctx.workspaceState.get<boolean>("branchmem.todosOnly", false));
  context("state", "loading");

  let agents = false;
  const checkAgents = async () => {
    agents = await agentsInstalled(memory);
    context("agents", agents);
  };
  checkAgents();

  // after "Install bm" the view can't know when the terminal is done, so
  // look again every few seconds for a while
  let waiting: NodeJS.Timeout | undefined;
  const waitForBm = () => {
    clearInterval(waiting);
    let left = 60;
    waiting = setInterval(() => {
      if (tree.state !== "missing" || --left <= 0) {
        clearInterval(waiting);
        checkAgents();
        return;
      }
      tree.refresh();
    }, 3000);
  };

  const windowId = randomUUID();
  ctx.environmentVariableCollection.persistent = false;
  ctx.environmentVariableCollection.description = "Lets bm open commit diffs in this window.";
  ctx.environmentVariableCollection.replace("BRANCHMEM_WINDOW", windowId);
  const requests = new DiffRequests(memory, git, windowId, log);

  const watch = (r: GitRepository) => {
    ctx.subscriptions.push(r.state.onDidChange(() => tree.refresh()));
    requests.watchRepo(r);
  };
  git.repositories.forEach(watch);

  ctx.subscriptions.push(
    view,
    branchView,
    { dispose: () => clearInterval(waiting) },
    view.onDidChangeCheckboxState(async (e) => {
      for (const [node, state] of e.items) {
        if ("entry" in node) await setTodo(tree, node.entry, state === vscode.TreeItemCheckboxState.Checked);
      }
    }),
    vscode.commands.registerCommand("branchmem.showBranch", (name?: string) => showBranch(name)),
    vscode.commands.registerCommand("branchmem.showCurrentBranch", () => showBranch()),
    git.onDidOpenRepository((r) => {
      watch(r);
      tree.refresh();
    }),
    git.onDidChangeState(() => tree.refresh()),
    vscode.workspace.onDidChangeWorkspaceFolders(() => tree.refresh()),
    vscode.window.onDidChangeWindowState((s) => {
      if (!s.focused) return;
      tree.refresh();
      checkAgents();
    }),
    vscode.window.onDidChangeActiveTextEditor(() => tree.refresh()),
    vscode.workspace.onDidChangeConfiguration((e) => {
      if (e.affectsConfiguration("branchmem.path")) {
        memory.configure();
        tree.refresh();
        checkAgents();
      }
    }),
    vscode.workspace.onDidSaveTextDocument((d) => d.uri.fsPath === tree.current?.file && tree.refresh()),
    log,
    requests,
    vscode.commands.registerCommand("branchmem.addNote", () => add(memory, tree, "note")),
    vscode.commands.registerCommand("branchmem.addTodo", () => add(memory, tree, "todo")),
    vscode.commands.registerCommand("branchmem.attachClipboard", () => attachClipboard(memory, tree)),
    vscode.commands.registerCommand("branchmem.refresh", () => {
      tree.refresh();
      checkAgents();
    }),
    vscode.commands.registerCommand("branchmem.showTodos", () => setTodosOnly(true)),
    vscode.commands.registerCommand("branchmem.showAll", () => setTodosOnly(false)),
    vscode.commands.registerCommand("branchmem.open", (e: Entry) => openEntry(memory, tree, e)),
    vscode.commands.registerCommand("branchmem.toggleTodo", (n?: Node) => setTodo(tree, entryOf(view, n))),
    vscode.commands.registerCommand("branchmem.revealInFile", (n?: Node) => revealInFile(tree, entryOf(view, n))),
    vscode.commands.registerCommand("branchmem.copyText", (n?: Node) => copy(entryOf(view, n)?.text, "Text")),
    vscode.commands.registerCommand("branchmem.copyHash", (n?: Node) => copy(entryOf(view, n)?.hash, "Hash")),
    vscode.commands.registerCommand("branchmem.agentsSetup", async () => {
      if (await agentsSetup(memory, log)) await checkAgents();
    }),
    vscode.commands.registerCommand("branchmem.agentsRemove", async () => {
      if (await agentsRemove(memory, log)) await checkAgents();
    }),
    vscode.commands.registerCommand("branchmem.install", async () => {
      if (await install()) waitForBm();
    }),
    vscode.commands.registerCommand("branchmem.openFile", async () => {
      const file = tree.current?.file;
      if (!file) return;
      try {
        await fs.access(file);
      } catch {
        vscode.window.showInformationMessage("This branch has no notes yet. Add one first.");
        return;
      }
      await vscode.window.showTextDocument(vscode.Uri.file(file));
    })
  );
  tree.refresh();
  // only used by tests
  return { shown: () => tree.current?.branch, pinned: () => tree.pinned, state: () => tree.state, agents: () => agents };
}

export function deactivate() {}
