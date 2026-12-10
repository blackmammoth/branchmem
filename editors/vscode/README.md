# Branch Memory

A sidebar for [branchmem](https://github.com/blackmammoth/branchmem). It shows the notes of whatever branch you're on. That's your own notes and todos, plus the commits and stashes that branchmem logged along the way. When you switch branches it switches with you.

![The sidebar with the notes, todos, commits and a stash of one branch](https://raw.githubusercontent.com/blackmammoth/branchmem/main/docs/sidebar.png)

From the sidebar you can

- add a note or a todo, or attach the screenshot that's on your clipboard
- click a commit or a stash to open all of its changes in one diff view
- tick todos off, and filter the list down to only the todos
- look at another branch's notes without checking it out, from the Branches section
- right-click an entry to copy its text or its commit hash
- have your AI coding agents write their decisions into the notes, with "Set Up AI Agents" in the `...` menu

The notes themselves are kept by the `bm` command. If it isn't installed yet, the sidebar says so and has an Install button that runs the install in a terminal. Other ways to get it are in the [install guide](https://github.com/blackmammoth/branchmem#install). If `bm` is installed but not on your PATH, point the `branchmem.path` setting at it.

MIT licensed.
