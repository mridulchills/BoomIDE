<picture>
  <source media="(prefers-color-scheme: dark)" srcset="https://px0.ai/logo/px0-logo-dark.png">
  <source media="(prefers-color-scheme: light)" srcset="https://px0.ai/logo/px0-logo-light.png">
  <img alt="BoomIDE" src="https://px0.ai/logo/px0-logo-dark.png" width="120">
</picture>

# BoomIDE

---

BoomIDE is a review workbench and speed-first IDE built for AI-generated code. It turns your browser into a zero-latency console with native Git and GitHub integrations, instant search across massive codebases, in-place quick fixes, and seamless handoff to local AI coding harnesses.

BoomIDE is a fork of [px0](https://github.com/px0-ai/px0) (px0-ai/px0) and keeps its license and attribution. The command is `boomide`; `px0` still works as an alias for the same binary.

As AI agents author more code directly from the terminal, engineering productivity is no longer constrained by how fast you type - it is constrained by how fast you can review, navigate, and verify changes. BoomIDE replaces heavy, multi-gigabyte editing suites with an instant, distraction-free environment built specifically for this review loop.

- < 1 ms cold start
- ~20–30 MB server daemon RAM (~100–180 MB total with browser tab, vs. VS Code's ~1,440 MB)
- Single static Go binary with zero runtime dependencies (no Electron, no Node, no CGO)
- ~280 languages tokenized natively via Chroma

See full performance benchmarks and comparisons at [px0.ai/benchmarks](https://px0.ai/benchmarks).

## Features

- Review workbench: Run `boomide` with no arguments to open a unified launchpad on a single port, browse projects, and keep unsubmitted review drafts across sessions.
- Pull request reviews & Git control: Review GitHub, GitLab, Gitea/Forgejo, and Bitbucket Cloud PRs directly (`boomide <pr-url>`), inspect scoped merge-base diffs, draft inline comments, 1-click agentic rebase for conflict resolution, squash and merge, browse commit diffs, and stage, commit, or push from the browser.
- Multi-turn agent threads: Anchor conversations to code ranges (`Alt+T`), stream live tool execution over Server-Sent Events, queue batch inline edits across files (`Alt+E`), and dispatch to Claude Code, Cursor Agent, Antigravity, OpenCode, Codex, Aider, or Goose.
- Unpushed commit review: Read the commits your branch is ahead of its tracking branch by, one file diff at a time, before you push them.
- In-place quick edits: Edit and save a file in the browser (`Cmd/Ctrl+E`, `Cmd/Ctrl+S`) with unsaved-change protection when an agent prompt is overkill.
- Fast navigation: Fuzzy file search (`Cmd/Ctrl+P`), symbol outline (`Cmd/Ctrl+Shift+O`), and workspace regex search (`Cmd/Ctrl+Shift+F`) in milliseconds.
- Remote-first: Spin up on any remote server, VM, or container in `< 1 ms` (`-host 0.0.0.0`) with sandboxed traversal guards and origin verification—no SSH keys, tunnels, or remote daemons required.
- Virtual rendering: Opens 400,000-line files smoothly by mounting only visible rows (~60 DOM rows); frees memory back to the OS after 15 seconds of inactivity.
- Rich code viewer: 14 built-in themes, rendered Markdown with Mermaid diagrams, CSV/TSV table view, image inspector, and optional zero-config LSP.

## Installation

Quick install (macOS, Linux, BSD):

```bash
curl -fsSL https://px0.ai/install.sh | sh
```

Build from source (requires Go 1.24+ and Node.js or Bun):

```bash
git clone https://github.com/px0-ai/px0.git
cd px0
make build
install -d ~/.local/bin && install boomide ~/.local/bin/
```

To update an existing installation:

```bash
boomide --update
```

## Usage

```bash
# Open the review workbench: pick any directory or paste a PR URL
boomide

# Inspect current directory
boomide .

# Inspect a specific directory or file
boomide ~/workspace/project
boomide main.go:42

# Review a pull request: GitHub, GitLab, Gitea/Forgejo/Codeberg, or Bitbucket Cloud
# (first time? see docs/features/pr-review-getting-started.md)
boomide https://github.com/owner/repo/pull/123
boomide https://gitlab.com/group/project/-/merge_requests/45
boomide https://codeberg.org/owner/repo/pulls/7
boomide https://bitbucket.org/workspace/repo/pull-requests/9

# Review changes in the terminal (side-by-side diffs, mouse and keyboard; no browser)
boomide tui
boomide tui ~/workspace/project

# In herdr: open boomide beside the current pane, or move focus between the two
# (bind it to a key, see docs/internals/terminal-ui.md)
boomide herdr toggle

# Review a GitHub pull request in the terminal (uses your `gh auth login`)
boomide tui https://github.com/owner/repo/pull/123

# Remote or headless server mode
boomide -host 0.0.0.0 -port 7777 ~/workspace

# Behind a reverse proxy under a subpath
boomide -base-path /rev-123/ -host 0.0.0.0 -port 7777 ~/workspace
```

When BoomIDE binds to `0.0.0.0`, it prints a `network` URL for every unique
non-loopback IPv4 address on the machine, using the port selected by the
listener:

```text
  url:        http://0.0.0.0:7777
  network:    http://10.0.0.15:7777
  network:    http://192.168.1.42:7777
```

`boomide tui` shows the current repository's staged, unstaged and untracked files
with color-coded side-by-side diffs inside the terminal, for example in a herdr
pane. Press `?` for the keys. It also does git: `s`/`u` stage and unstage a file,
hunk or selected lines, `c` commits with an AI-written message, `P`/`U` push and
pull, `L` reviews unpushed commits and `B` reviews the branch against the
branch it was cut from. Under the file list a branch graph draws the branch and
its base in coloured lanes, the way VS Code's Source Control graph does: the
branch's commits in blue, the base's in orange (its new commits above the
merge-base, its history below), the upstream's in purple, with `[branch]`,
`[origin/branch]` and `[origin/main]` labels on the tips. `⏎` on a commit
opens its diff, `ctrl+g` hides or shows the graph, `b` picks another base and,
in the graph, `F` fetches the base's remote so the base lane gains its new
commits (nothing fetches in the background, nor during a pull request review).
The graph and the `B` and `L` views refresh themselves when the agent commits.
See [docs/internals/terminal-ui.md](docs/internals/terminal-ui.md).
Inside herdr, `px0 herdr toggle` opens it beside a coding agent, and `a` types the
pane. `Cmd+P` opens any file by fuzzy name, `Cmd+Shift+F` searches the whole
workspace, `o` views the current file and `e` edits it in Neovim (`nvim`).
`alt+click` or `ctrl+click` a word in the viewer or the diff (or press `gd` on a
line) opens its definition; hold alt or ctrl and move the pointer to underline
what a click opens. `cmd+click` cannot work in a terminal, which never reports
the cmd key with the mouse. `esc` walks back through the jumps.
Press `?` for the keys; see [docs/internals/terminal-ui.md](docs/internals/terminal-ui.md).
Inside herdr, `boomide herdr toggle` opens it beside a coding agent, and `a` types the
selected code plus a comment into that agent's prompt.

In a narrow pane, long lines scroll sideways: shift+left and shift+right move
the focused pane, `0` returns to column 0, and shift+wheel or a trackpad's
horizontal swipe scrolls the pane under the pointer. A dim `‹` or `›` marks text
hidden on that side. The old and new diff columns scroll together. `<`/`>`
narrow and widen the file list, `-`/`=` move the divider between the old and new
columns, and `ctrl+b` hides or shows the file list; dragging either divider with
the mouse does the same.

In `px0 tui`, `R` lists the repository's open GitHub pull requests (Enter opens
In `boomide tui`, `R` lists the repository's open GitHub pull requests (Enter opens
one), or pass a pull request URL to open it directly. In a pull request:
`c` comments on the selected lines, `C` lists the review comments and your
drafts (`d` deletes a draft), `A` approves, `X` requests changes, `M` merges
after a confirmation, and `f` sends a review comment to the coding agent.
Comments you write are drafts until you approve or request changes.

With no target, BoomIDE serves the [review workbench](docs/features/workbench.md)
instead, which runs each directory or PR you open as its own BoomIDE under
`/w/<id>/` on the same port. Its list of what you opened is saved in
`$XDG_STATE_HOME/px0/workbench.json` (or `~/.px0/workbench.json`).

Open the address that is reachable from your local machine. The list can
include LAN, VPN, and container-network addresses, depending on the remote
host's interfaces.

Access securely over Tailscale, WireGuard, reverse proxy, or Cloudflare Tunnel
with zero remote setup overhead and workspace-confined file access
(path traversal protection & DNS rebinding checks). Anyone who can reach the
address can also edit files in that workspace, so expose it only over trusted networks.
The workbench goes further: anyone who can reach it can browse and open any directory BoomIDE can read.

## Development

```bash
git clone https://github.com/px0-ai/px0.git
cd px0

# Run tests
make test

# Live frontend development (serves web/ assets directly from disk)
go run . -dev .

# Build binary
make build
```

## Benchmarks

```bash
# Clone the benchmark corpus (~3 GB: Linux, Kubernetes, TypeScript, etc.)
./benchmark.sh --clone

# Run benchmarks across the corpus
./benchmark.sh

# Compare boomide directly against VS Code on the current workspace
./benchmark.sh --vscode .

# Profile memory lifecycle (index, search, idle memory release)
./benchmark.sh --memory bench-repos/linux
```

> **Architecture & Memory Accounting**: BoomIDE separates the lightweight native Go daemon from the browser-rendered UI. The Go server consumes ~20–30 MB resident RAM (RSS). The active browser tab allocates ~80–150 MB for DOM nodes, V8 JS runtime, and GPU compositing. Combined, the total local memory footprint is ~100–180 MB (~85–90% lighter than Electron IDEs like VS Code at ~1,440 MB, which bundle dedicated Chromium and Node runtimes). In remote or container environments (`boomide -host 0.0.0.0`), the remote host pays strictly the ~20–30 MB server cost. See [BENCHMARKS.md](BENCHMARKS.md) for full methodology and breakdowns.

## Documentation

- [Docs](https://px0.ai/docs)
- [Benchmarks](https://px0.ai/benchmarks)
- [Blog](https://px0.ai/blog)
- [Changelog](https://px0.ai/changelog)
- [Partners](https://px0.ai/design-partners)

## License

[MIT License](LICENSE) © Arpit Bhayani
