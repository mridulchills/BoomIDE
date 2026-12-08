# Terminal UI (`boomide tui`)

`boomide tui [directory | pr-url]` reviews a repository's changes, or a GitHub pull
request, inside a terminal pane instead of a browser window: a changed-files
list on the left, a color-coded diff on the right. It is built for reading what
a coding agent changed and moving around the code; it never edits file contents
itself. Its only writes are the git actions the reviewer triggers (stage,
unstage, commit, push, pull), all done by the engine.

The terminal UI is a client of the same engine the browser UI uses. It lives
entirely under `internal/tui/` plus five small root files (`tui_cmd.go` and
`herdr_cmd.go` for the commands, `tui_pr.go` for pull request review, and
`tui_api.go` and `tui_commit.go` for the TUI's git endpoints) and short `tui`
and `herdr` dispatches in `main.go`. Nothing under `web/` is touched, and
`server.go` gains only the small `handleDefFrom` hook for go to definition (its
logic lives in `godef.go`), so syncing from upstream stays conflict-free.

## How it reaches the engine

`boomide tui` starts the engine in-process on a loopback ephemeral port
(`startTUIEngine` in `tui_cmd.go`: the same `NewServer` the browser uses, bound
to `127.0.0.1:0`) and hands the UI one thing: its base URL. The UI talks to it
over BoomIDE's existing JSON API:

| Need | Endpoint |
| :--- | :--- |
| Workspace name, git availability, scan-ready flag | `/api/meta` |
| Changed files, staged flags, branch, ahead/behind | `/api/git/refresh`, `/api/git/stream` (SSE `git-status`) |
| A file's diff against `HEAD` | `/api/diff` |
| Contents of an untracked file (rendered all-added) | `/api/raw` |
| A staged file's diff (index against `HEAD`) and an unstaged file's diff (working tree against the index) | `/api/tui/diff?side=staged\|unstaged` (new, read-only) |
| Stage or unstage a whole file; stage or unstage one hunk patch | `/api/git/stage`, `/api/git/unstage`, `/api/git/hunk` |
| AI commit message (an agent job, polled) and the commit, both refused with 409 when nothing is staged | `/api/tui/commit-message` (new) + `/api/agent/job`, `/api/tui/commit` (new) |
| Push (never forced) and pull (fast-forward only) | `/api/git/push`, `/api/git/pull` |
| Commits ahead of the tracking branch, a commit's files, its details, one file's diff in it | `/api/unpushed`, `/api/commitfiles`, `/api/commitdetail`, `/api/diff?ref=<sha>` |
| The current branch against its base branch | `/api/tui/branch` (new, read-only), then `/api/diff?base=<merge-base>&ref=<head>` per file |
| The branch graph: the branch's commits, the base's (new ones and the history under the merge-base) and the upstream's in one topological list, with parents and a history class, plus ahead/behind against base and upstream | `/api/tui/graph` (new, read-only) |
| Fetch the remote the graph's base lives on | `/api/tui/fetch` (new, `POST`) |
| The branches that can be the base, and choosing one | `/api/tui/bases` (new; `GET` lists, `POST {"base": ref}` chooses, `""` resets) |

Every state-changing call is a JSON `POST` carrying the engine's own address in
its `Origin` header, which is what the engine's `localPost` check requires.
The git `/api/tui/*` endpoints are the only engine additions for git. The
per-side diff, branch, graph and bases endpoints live in `tui_api.go`, because
no existing endpoint gave a per-side index diff, a merge-base comparison or a
base branch choice; all are read-only except the bases `POST`, which changes
only the session's in-memory base choice, and the fetch `POST`, which updates
remote-tracking refs and nothing else (not the branch, not the working tree). The commit two live in
`tui_commit.go` and reuse the browser's commit and prompt code, but they never
stage: the browser's `/api/git/commit` and `/api/git/commit-message` run
`git add -A` when the index is empty, and the TUI's file list can lag the
index, so `px0 tui` commits only what the reviewer staged. Like
`/api/tui/pr/list` below, `serveTUIEngine` registers them all only on the
terminal UI's own engine, so `server.go` is unchanged.
| Fuzzy file names (file finder) | `/api/find` |
| Workspace text and regex search | `/api/search` |
| Any file's lines, tokenized for syntax colors, in chunks | `/api/file` |
| Go to definition, ranked by the clicked file's imports and location (the `from` and `qual` parameters; without `from` it is the plain word search the browser UI uses) | `/api/def` |

The in-process loopback choice keeps the UI free of engine internals (the
engine is `package main` and could not be imported anyway), needs no second
process or port bookkeeping, and costs nothing at startup: the workspace is
indexed in the background and the engine announces readiness on its change
stream, so the first frame never waits on a big tree.

Two engine behaviors shape the client:

- The change stream fires when the *file list* changes, not when an already
  modified file is edited again. The UI therefore also re-reads the open file's
  diff every 1.5 s and redraws only when its content differs. A poll is skipped
  while an earlier read is still running, answers that arrive out of order are
  dropped, and a failed re-read keeps the diff already shown. If the stream
  breaks, the footer shows why until the next snapshot arrives.
- `/api/diff` is working tree against `HEAD`, so a file that is staged and then
  edited again would show the same combined diff in both groups. The Staged
  group therefore reads `/api/tui/diff?side=staged` (index against `HEAD`) and
  the Unstaged group `/api/tui/diff?side=unstaged` (working tree against the
  index). An engine without that endpoint (404) falls back to `/api/diff`.

## Package map

Each package has a small surface and tests plus a benchmark (`make verify`).

| Package | Responsibility |
| :--- | :--- |
| `internal/tui/engine` | The `Client` interface (`Meta`, `Changes`, `Diff`, `Subscribe`), the plain data it returns, the HTTP implementation, and `Fake` for tests. `Switch` is a `Client` whose engine can be swapped. `PRAPI` (`pr*.go`) is the separate pull request interface. The separate `Git` interface (`git.go`, `git_http.go`, `git_fake.go`) holds every git action. `CommitSource` (`graph.go`) reads the branch graph, its commits and its bases; `Switch` forwards it to the current engine. The only package that knows about HTTP. |
| `internal/tui/engine` | The `Client` interface (`Meta`, `Changes`, `Diff`, `Subscribe`), the plain data it returns, the HTTP implementation, and `Fake` for tests. `Switch` is a `Client` whose engine can be swapped. `PRAPI` (`pr*.go`) is the separate pull request interface. Navigation has its own small `Navigator` interface (`Find`, `Search`, `File`) in `nav*.go`, with its own HTTP implementation and `NavFake`; go to definition is the separate optional `Definer` interface beside it. The only package that knows about HTTP. |
| `internal/tui/diffmodel` | Pure data: aligns a file's rows into side-by-side pairs and a unified list, with word-level spans for the intra-line highlight. |
| `internal/tui/theme` | Catppuccin Mocha palette and the diff tints derived from it (line wash, stronger word emphasis, selection, hunk header). |
| `internal/tui/keymap` | Central data-driven key table: contexts, actions, bindings, canonical key names (`cmd` is `super`), and help generation. |
| `internal/tui/selection` | The `Selection` value (path, side, line range, text) and the `Sink` interface (`Send(selection, comment)`) with a no-op default. |
| `internal/tui/diffview` | Draws a `diffmodel.Model` into exactly-sized rows for the viewport only, maps screen positions to rows/sides, and extracts a `Selection`. |
| `internal/tui/branchgraph` | Pure, like `filelist`: turns an `engine.Graph` into the branch graph panel's rows (summary, upstream, commits), lays out the lanes (`lanes.go`), colours them, moves the commit cursor, scrolls, and hit-tests clicks. |
| `internal/tui/filelist` | The same for the file panel: grouping, cursor movement, scrolling, hit testing. |
| `internal/tui/hunkpatch` | Pure: builds the patch text for a whole hunk or for only the selected changed lines, for staging or unstaging. |
| `internal/tui/textedit` | A small multi-line text buffer with a cursor, used for the commit message. |
| `internal/tui/codeview` | Draws source lines (the engine's token markup) with line numbers, syntax colors, cursor, selection and an optional underlined word, for the viewport only. `TokenAt` and `Primary` find the identifier at a column or on a line. |
| `internal/tui/nav` | Code navigation: the file finder, workspace search, file viewer, go to definition (lookup, picker and back stack) and editor hand-off, installed with `nav.Install`. Reads the engine through `engine.Navigator` and `engine.Definer`. |
| `internal/tui/app` | The Bubble Tea model: layout, input, live refresh, overlay panels, footer notices (`NoticeMsg`). |
| `internal/tui/herdr` | Everything that talks to herdr behind a small `Client` interface: the Cmd+E toggle, the `Sink` that types into the agent pane, the message format, the `CLI` implementation and a `Fake`. |
| `internal/tui/handoff` | The `a` key: a comment prompt panel plus the action and binding that send the selection to the agent. Wired in with `handoff.Install(&cfg)`. |
| `internal/tui/gitactions` | Git for the terminal UI, built only from the extension points: `Install(&cfg, git)` registers its keys, actions and panels. |
| `internal/tui/prreview` | GitHub pull request review: the `R` list, comment, approve / request changes, merge and fix-with-agent panels. Built only from the extension points below. |
| `internal/tui` | `Run`: wires a client to the model and runs the program. |

## Behavior

- **Groups.** Staged, Unstaged and Untracked, each with status letters
  (`M A D R C U !`).
- **Diff.** Side by side with line numbers; green and red washes for added and
  removed lines and a brighter wash on the words that changed. Only the rows
  that fit the viewport are rendered, so a 100,000-row diff scrolls as fast as
  a small one. The view starts side by side at any pane width where two
  columns fit, and starts unified only when the diff pane is narrower than 60
  columns. `v` always switches between side by side and unified, and that
  choice holds across resizes.
- **Mouse.** Click a file to open it, wheel to scroll the list or diff, drag
  over diff lines to select them (dragging past the edge scrolls). The column
  you start in decides old or new side. A selection stays inside the hunk it
  started in, so its line range always matches its text. shift+wheel and the
  horizontal wheel scroll the pane under the pointer sideways; dragging the
  line between the file list and the diff, or between the old and new columns,
  resizes them.
- **Keyboard.** `q` quits, `?` shows help generated from the keymap. Single
  letters inside lists: `j`/`k` move, `g`/`G` jump, `n`/`N` hunks, `V` selects
  lines, `v` toggles unified, `tab` switches focus, `[`/`]` step through files.
- **Git.** Keys come from `gitactions`; `?` lists them.
  - `s` / `u` stage / unstage. In the file list they act on the open file; in
    the diff they act on the hunk under the cursor, or on only the selected
    changed lines (`V` selects). An untracked file is staged whole.
  - `c` or `⌘⏎` opens the commit panel, prefilled with a message the coding
    agent writes for the staged changes (a loading line shows meanwhile, and
    typing your own is fine). The agent is the harness saved in px0's settings,
    the one the browser UI's picker selects; with none selected the panel says
    so and you write the message yourself. `⌘⏎` or `ctrl+s` commits, `esc`
    cancels, an empty message is refused, and with nothing staged it says so
    instead. While a pull request is under review, `c` in the diff comments on
    the selection instead; `installTUIFeatures` (`tui_cmd.go`) picks between
    the two.
  - `P` pushes (never forced) and `U` pulls (fast-forward only, never merges);
    the footer shows progress and git's own error text on failure. Git never
    prompts on the terminal: `px0 tui` sets `GIT_TERMINAL_PROMPT=0` and
    `GIT_SSH_COMMAND='ssh -o BatchMode=yes'`, so a missing credential or ssh
    passphrase fails with git's error instead of drawing over the UI. An ssh
    you chose is left alone: when `GIT_SSH_COMMAND` or `GIT_SSH` is set, or the
    repository's git config sets `core.sshCommand`, `GIT_SSH_COMMAND` is not
    set, since it would override your choice.
  - `L` in the file list lists the commits the branch is ahead of its
    upstream. `⏎` on one opens its files in the normal file list, each with
    the diff that commit made. `l` keeps its usual meaning.
  - `B` lists the files the branch changes against its base branch (the branch
    it was most likely cut from, see "Branch graph and live refresh"; `main`
    is not assumed) from their merge-base, committed changes only.
  - `esc` in the file list leaves a commit or branch view for your changes.
  - `b` lists the branches the current branch could be based on; `⏎` makes the
    highlighted one the base (the graph and `B` switch at once), `a` goes back
    to the automatic choice. The choice is kept for the session, per
    repository and branch. It is refused in a pull request review, where the
    base is the pull request's.
  - The branch graph (below) and the open `B` and `L` views refresh on their
    own; see "Live refresh".
  - Every failure shows in the footer; none ends the session.
  Sideways scrolling and sizes (see below): shift+left/right scroll the focused
  pane, `0` returns to column 0, `<`/`>` resize the file list, `-`/`=` (or `+`)
  move the old/new divider, `ctrl+b` hides or shows the file list, `ctrl+g` the
  branch graph under it.
- **Code navigation** (`internal/tui/nav`). Keys: `cmd+p` finder, `cmd+shift+f`
  search, `o` view the current file, `e` edit it.
  - *File finder.* A query box over live fuzzy results from `/api/find`.
    Each key press starts a new engine call off the update loop and cancels the
    previous one; answers for an older query are dropped, so typing never waits.
    While the engine is still indexing, the finder asks again every 500 ms
    until the engine is ready, so new files appear without a key press; such a
    refresh keeps the cursor on the file it was on, while the answer to an
    edited query starts at the top match. Arrows or `ctrl+n`/`ctrl+p` move,
    `enter` opens the file in the viewer, `esc` closes. Plain letters always
    type; `tab` moves focus to the results, where `j`/`k`/`g`/`G` move and `/`
    or `i` returns to the query.
  - *Workspace search.* `/api/search` results grouped by file, each match with
    its line number and the matched text highlighted. Typing waits 150 ms before
    searching; `alt+r`, `alt+c`, `alt+w` toggle regex, case and whole word.
    Zero results and an invalid regular expression each get their own message.
    `enter` opens the viewer at the match's line.
  - *File viewer.* Drawn in the diff pane only, in place of the diff: the file
    list and the branch graph stay on screen at their size. It shows line numbers and syntax colors from the engine's
    tokenized lines. The file is fetched 1,000 lines at a time, with each
    line's raw text beside its markup, and only the chunks near the viewport
    are kept, so a huge file costs what a screenful costs. A line whose markup
    does not say what the raw text says is drawn from the raw text without
    colors (`codeview.Align`): the engine's highlighter breaks lines at a lone
    carriage return, which pushes later markup down, while line numbers and
    search count newlines only. Wheel and keys scroll; `V` or a mouse drag
    selects lines. The selection is a `selection.Selection`, and
    `Host.Selection` returns it while the viewer is open, so `a` sends it to
    the agent as in a diff (the comment box replaces the viewer). It covers
    only loaded lines next to the cursor, so its line range always matches its
    text. `esc` clears the selection, then walks back through any definitions
    you jumped through, then returns to where you came from (the finder or
    search with its results intact, or the diff, at the line it was on).
    While the viewer shows a file, `tab`, `<`, `>`, `ctrl+b` and `ctrl+g` keep
    their meaning, a click or the keys on the file list work as usual (choosing
    a file replaces the viewer with that file's diff), and the keyboard and
    mouse inside the pane belong to the viewer. `o` opens the viewer the same
    way, since it is the same viewer.
  - *Go to definition.* `alt+click` or `ctrl+click` on a word in the viewer or
    in either side of the diff (side by side or unified), or `gd` on the cursor
    line (the word last clicked on that line, else its first call), opens the
    word's declaration in the viewer, in the diff pane, at that line. A plain click keeps its
    meaning. `cmd+click` is not possible: a terminal never reports the cmd key
    with a mouse event (Ghostty encodes only shift, alt and ctrl), so it
    arrives as a plain click. ctrl+click may be taken by the multiplexer
    first (herdr tries to open a link under the pointer), which is why alt is
    the primary gesture. `gd` works by letting `g` jump to the top at once and,
    if `d` is the very next key, undoing that jump; the keymap lists `gd` for
    the help overlay only.
    - *Underline.* With mouse mode 1003 on (only in the viewer and with a diff
      on screen; every other screen stays on 1002), motion with `alt` or
      `ctrl` held underlines the one identifier under the pointer. A modifier
      pressed alone sends no event, so the underline appears on the first
      motion. It marks "looks like a name", not "resolved": no engine call is
      made while hovering, and a `tea.WithFilter` (`app.MotionFilter`) drops
      motion that changes nothing before it reaches the update loop, so the
      screen is redrawn only when the word under the pointer changes.
      Keywords, predeclared names, numbers, strings and comments are not
      underlined and a click on them does nothing.
    - *Lookup.* `engine.Definer` over `/api/def?sym=&from=&qual=&line=`, index
      only: no language server, no type checker and no extra process (the TUI
      engine keeps its LSP manager off). The engine (`godef.go`) reads the
      clicked file's import block with `go/parser` (imports only), maps
      `pkg.Sym` through the imports and the `go.mod` module paths (and local
      `replace` directives) to one directory, and scans only that directory,
      so the 400-file cap of the browser's search no longer applies; a
      package outside the workspace reports "outside the workspace" instead
      of guessing. Other names are searched in the file's own directory, then
      its module, then the workspace.
    - *Selectors on values.* For `x.Name` where `x` is not an import, the
      engine (`godef_scope.go`) parses the clicked file only and finds the
      declaration of `x` in scope at `line` (the line of the click in the file
      on disk; the old side of a diff sends none): a parameter, receiver,
      named result, `var`, `:=`, range variable or type-switch binding. It
      reads the type from what is written (`T`, `pkg.T`, `&T{}`, `new(T)`,
      `make(T, ...)`, a type assertion, an index or range over one of those),
      and `godef_members.go` then looks for `Name` as a field, interface
      method or method of that type in the type's package directory, following
      embedded types, aliases and dot imports a few hops. Each package file
      is reduced with `go/parser` to a small summary (its types' members and
      the methods per receiver), kept in an LRU of at most 256 files and
      checked against the file's size and modification time. A type outside
      the workspace reports "outside the workspace". When the type cannot be
      read (`x := f()`, `f().Name`) or the type lacks the member, every struct
      field, interface method and method named `Name` is listed instead,
      methods and nearest first (files that may declare such a field are
      parsed with `go/parser`; a plain name never matches a field).
      Declarations of plain names are found by a line scan that also
      understands grouped `const (`, `var (` and `type (` blocks. The state
      kept between lookups is the module table (one small entry per
      `go.mod`), rebuilt when the index is, and the summary LRU.
    - *Result.* One candidate jumps. Several open a small picker (path:line
      and the declaring line; `⏎` opens, `esc` cancels), also drawn in the
      diff pane rather than as a box over the screen. None shows a one-line
      notice. The places jumped from form a back stack of at most 64 entries;
      a jump from the diff starts a new trail and `esc` in the viewer returns
      to the diff where the click was.
  - *Editor.* `e` suspends the UI and runs Neovim (`nvim`) on the
    current file at the current line (`+<line>`), through Bubble Tea's process
    exec. When the editor exits the UI resumes and re-reads the change list and
    the open diff (and the viewer's file). A missing `nvim`, or a file that is
    not on disk, is reported in the footer. px0 itself never writes files.
- **Kitty keyboard protocol.** The view requests keyboard enhancements, so
  terminals that report them (Ghostty) deliver Cmd chords as `super+<key>`;
  other terminals keep working with single keys.

### Branch graph and live refresh

The file list pane is split: changed files on top, the **branch graph** below
(`internal/tui/branchgraph`, drawn by `app/graph.go`). It draws what VS Code's
Source Control Graph draws for one branch: one list of commits, newest first,
in coloured lanes.

```
 ⎇ Branch graph
 feat/x → origin/main ↑2 ↓2        branch, base, commits ahead and behind the base
   upstream origin/feat/x ↑1        the upstream, when one exists (✓ when level)
   ○ f6e5d4c [origin/main] land B  1h  amy     ○ a commit of the base
   ○ 0a1b2c3 land A                3h  amy
 ● │ a1b2c3d [HEAD → feat/x] fix   2h  bob     ● a commit of the branch
 ● │ 9d8c7b6 [origin/feat/x] add   3h  bob     ◎ a merge commit
 ○─╯ 4e5f6a7 the merge-base        1d  amy     the lanes meet here
 ○   7c8d9e0 older history         2d  amy     the base's history goes on
```

- **Lanes and colours.** Three histories, as VS Code's `scmGraph` colours them:
  the branch's own commits (those the base lacks) and their lane in blue, the
  base's commits (the ones the branch lacks, and everything under the
  merge-base) in orange, commits only the upstream has in purple. A lane takes
  the colour of the last commit drawn in it, so the branch's lane is blue down
  to the merge-base, where it runs into the base's orange lane (`╯`); a lane a
  merge opens for its second parent takes that parent's colour. The branch
  keeps the leftmost lane; the base and the upstream take lanes to its right
  when their tips are not on the branch, so a base that gained commits shows as
  its own lane splitting off at the merge-base. When the base gains a commit
  the next read draws it at the top of the base's lane. The shapes tell the
  histories apart without colour: `●` the branch's and the upstream's commits,
  `○` the base's, `◎` a merge. Colours go through the theme and the terminal's
  colour profile (`NO_COLOR` strips them), and the lane characters are plain
  box-drawing characters, so the graph reads the same in one colour.
  `Layout` draws one row per commit: a commit sits in the leftmost lane that
  expects it, its first parent continues the lane, further parents (a merge)
  open or join other lanes, and lanes that expected the same commit join with
  `╯`. At most 6 lanes are drawn.
- **Labels.** The tip of the checked-out branch, of its upstream and of the base
  carry `[name]` labels in their history's colour (`[HEAD → name]` when the
  panel is 64 columns or wider). Refs that point at one commit share its row.
  An upstream that is the base itself (`git checkout -b x origin/main`) is
  labelled once, as the base.
- **What is listed.** `/api/tui/graph` lists four parts, each with its own
  budget of at most 100 commits (`limit`, at most 200), so a base that moved a
  lot cannot push the branch's own commits out: the branch's commits
  (`git log --topo-order HEAD ^base`; in a pull request review, those since
  the pull request's merge-base), class `head`; the base's commits the branch
  lacks (`base ^HEAD`), class `base` with `incoming` set; the upstream's own
  commits (`upstream ^HEAD ^base`), class `remote`; and the history under the
  merge-base (`git log -n<limit> <merge-base>`), class `base`. Every walk stops
  at the merge-base or at a tip, so a 2-second poll never walks the whole
  history. The parts are merged newest first, never a commit before one of
  its children, so the lanes draw row by row; each commit has its parents.
  When the branch's or the base's new commits pass the budget, a gap row
  follows the last listed one in its lane (`┊ … N more base commits`, or
  `… N more commits` for the branch's; `more` counts the branch's), and the
  lane goes on to the merge-base and joins the others there, as a commit above
  the merge-base whose parent is not listed continues to the merge-base. The
  base's older history is just cut.

- **The base** is not assumed to be `main`. On the default branch itself the
  default branch is the base. Otherwise the engine takes the branch the
  current branch was created from, as its reflog's creation record
  (`branch: Created from <ref>`) names it, when that branch still exists. A
  branch cut with no start point (`git checkout -b x`, `git switch -c x`) is
  recorded as created from `HEAD`; then the engine reads the `checkout: moving
  from <X> to x` entry HEAD's reflog wrote at that moment and takes `<X>`. When
  that branch is a local one with a remote twin (`main` and `origin/main`), the
  one with fewer commits ahead wins, so a stale local `main` does not claim
  commits the branch got by rebasing onto, or merging, `origin/main`.
  Failing that it ranks a short list of candidates: `origin/HEAD`'s target and
  the local and remote branches named `main`, `master`, `dev`, `develop`,
  `staging` or `trunk` that exist. A candidate that contains HEAD (the branch
  was merged into it), or whose merge-base with HEAD is one of the commits made
  on the branch (per its reflog; a branch cut from this one), only counts when
  no other is left. Among the rest the fewest commits ahead wins; ties go to
  `origin/HEAD`, then that name order. The branch's own refs are never
  candidates. Ranking runs one at a time with a 10-second limit on its git
  calls, and the last ranking is reused while the candidates have not moved and
  HEAD has only moved forward (the agent committing), so polling costs a few
  `rev-parse`-sized calls. `B` uses the same base.
  The reflog is all the engine knows, so the pick can be wrong: only commits
  made on the branch with `git commit` count as its own, not ones that arrived
  by pull, rebase or cherry-pick, so a branch cut from such a commit is not
  recognised as a child; and a branch created elsewhere (another worktree, a
  clone) or whose reflog expired falls back to the ranking. `b` overrides a
  wrong pick (above); it lists the same candidates, best first.
  In a pull request review the graph is the pull request's head against its
  base branch, the "upstream" is the head GitHub holds, so commits you added on
  top sit above its label and count in its `↑`, and the base lane is the pull
  request's base, which cannot be changed.
- **No upstream** is fine: the upstream line and its label are left out. A branch with nothing ahead says so; no base branch, no
  commits, or a directory outside git shows the reason in the panel.
- **Selecting.** `tab` moves focus files → graph → diff. In the graph `j`/`k`,
  `g`/`G`, `pgup`/`pgdn` move; `⏎` (or a click on a commit) opens the commit's
  files with its diff, the same view `L` gives, and `esc` returns to your
  changes. In a pull request review the commit is read from the pull request's
  checkout, not the local repository (`engine.CommitSource` follows the
  `Switch`, while the git actions always act on the local one). `F` fetches
  the remote the base lives on (`engine.Git.Fetch`, `POST /api/tui/fetch`:
  `git fetch --no-tags --prune <remote>` with a 2-minute limit), like VS Code's
  fetch button, and the graph re-reads, so `origin/main` moves and the base
  lane gains its new commits. `F` is bound in no other context, so the graph
  hides no global key (`f` stays the pull request's fix-with-agent). It runs
  only when asked: nothing fetches in the background, and the 2-second
  refresh only reads local refs. A base that is a local branch has no remote
  to fetch, and the engine of a pull request refuses (its base moves with a
  pull); both say so. In a pull request review `installTUIFeatures`
  (`tui_cmd.go`) refuses `F` with a notice and never fetches the local
  repository, whose base the graph is not showing. One push, pull or fetch
  runs at a time.
- **Size.** `ctrl+g` hides or shows the panel. The panel is half of the pane by
  default, at least 6 rows (title included) with at least 4 rows left for the
  files; in a window too short for both it is left out. Drag its title row to
  resize it. The width keys and the width divider work as before, and the
  panel goes away with the file list (`ctrl+b`).

**Live refresh.** The change stream fires when the file list changes, and a
commit does empty part of it, but a pull, a push, a checkout, or a commit
that changes no listed file moves HEAD without it. So three things re-read git
state without a key press:

- *The graph* reads when a snapshot arrives on the change stream and every 2
  seconds (`Config.RefreshInterval`), but only while the panel is on screen:
  hidden with `ctrl+g` or `ctrl+b`, or left out of a short window, it is not
  read until it shows again. It reads the engine's `/api/tui/graph`
  (a few `rev-parse`s and one bounded `git log` per listed part); a read is skipped while one is
  in flight, and a change that arrives meanwhile makes it read once more when
  that one ends. The panel redraws only when the graph differs. The cursor
  stays on the same commit by hash; it follows the newest commit until you move
  it; if the commit is gone (a rebase) it stays at the same position. A failed
  read keeps the graph shown. If the engine behind a `Switch` cannot draw a
  graph, the panel is cleared rather than keep showing the previous engine's.
- *The `B` view* is a `FileView` with a `Rev` and a `Refresh`. On the same timer
  the app calls `Refresh`; when the files or `Rev` changed it replaces the list
  and keeps the open file selected while it is still listed (nearest file
  otherwise), re-reading its diff. A failed or unavailable read keeps the view;
  leaving the view stops refreshing it. Commit views are fixed points and do
  not refresh.
- *The `L` panel* starts its own timer (`unpushedTick`, numbered per opening so
  an earlier opening's timer stops) and swaps in the re-read list keeping the
  cursor on the same commit; when everything has been pushed it closes and says
  so.

### Sizes and sideways scrolling

A pane that is too narrow for its text has two remedies: change the pane
widths, and scroll the text.

- **Sizes** live in `app.sizes` for the session (nothing is written to disk) and
  are applied by `layoutFor` to every window size, so they survive resizes. The
  file list is 12 columns at least and leaves the diff at least 24; each
  side-by-side column keeps at least 12 (panes too narrow for two columns stay
  equal). The old column's width is stored as a share of the diff pane, so it
  scales with the window. `ctrl+b` hides the list entirely and moves focus to the
  diff; `tab` and `esc` keep focus there while the list is hidden. Resizing the
  list brings it back. Defaults are unchanged: list 28% of the window (22 to 42
  columns), equal columns.
- **Dividers.** `layout.onListDivider` and `onColDivider` give the cells the mouse
  can grab. A press there starts a divider drag instead of a selection, and
  motion sets the width from the pointer's column.
- **Scrolling.** The file list and the diff each keep their own offset (`fHScroll`,
  `dHScroll`), clamped to the longest row (`filelist.Longest`, and
  `diffmodel.Model.MaxText` / `MaxWide` through `diffview.MaxScroll`). The old
  and new columns share one offset so matching lines stay aligned. Only the
  text scrolls: line numbers, the sign and the file status letter stay put. A
  dim `‹` leads a row with text hidden on the left and `›` ends one with text
  hidden on the right. Hunk headers and review comments scroll with the code.
  Opening another file returns the diff to column 0.
- **Selection** and the hand-off use `diffmodel` text, not the drawn slice, so
  scrolling never changes what `a` sends. Rendering still draws only the visible
  rows and, per row, reads only up to the visible edge, so a 100,000-row diff
  scrolls sideways as fast as a small one (`BenchmarkViewLargeDiffScrolled`).

## Extension points

Later features add to the UI without editing core views:

- **Keys.** `keymap.Map.Register(Binding{Keys: []string{"cmd+p"}, Action: "panel:finder", ...})`.
  Bindings are per context and later registrations win.
- **Actions.** `app.Config.Actions` maps an action name to an `ActionFunc(Host)`.
  It can also replace a built-in action.
- **Panels.** `app.Config.Panels` registers modal views; the action
  `panel:<id>` opens one. A panel gets every message while open and closes
  itself through `Host.ClosePanel`. The help overlay is itself a panel.
- **Host.** What panels and actions may ask of the app: the current
  `Selection`, the open `Change`, the latest `Snapshot`, `OpenPanel`,
  `ClosePanel`, `SendSelection`, `SendToAgent`.
- **Selection and sink.** The selection is a plain value
  (`selection.Selection{Path, Side, StartLine, EndLine, Text}`) produced by a
  mouse drag or by `V` on the keyboard. `selection.Sink.Send(sel, comment)`
  receives it through `Host.SendToAgent(sel, comment)` (or
  `Host.SendSelection()`, which sends the current selection with no comment);
  the default `selection.Noop` discards it. `boomide tui` configures a
  `herdr.Sink`.
- **Notices.** A panel or action returns `app.Notify(text)` or
  `app.NotifyError(text)` to show a message in the footer for a few seconds.
  A feature that changed what the app shows returns
  `app.NoticeMsg{Text: text, Reload: true}` instead, which also re-reads the
  workspace description and the open file's diff.
  Any key press also clears it.
- **Workbench.** `app.Workbench` (a type assertion on the `Host`) is what
  actions that change things need beyond `Host`: `Notify` (footer message: info
  and error clear at the next key, busy stays until replaced), `DiffTarget`
  (the open diff, the hunk under the cursor and the changed rows a selection
  covers), `ShowFiles` / `ShowChanges` (replace the file list with a
  `FileView`: a title, files and a loader for each file's diff, which is how
  commit and branch views reuse the diff view) and `Reload`.
- **Callback.** An async command returns `app.Callback(func(Host) tea.Cmd)`
  to apply its result on the app's own goroutine.
- **Engine.** Everything the UI reads comes through `engine.Client`, every
  git action through `engine.Git` and the branch graph through
  `engine.CommitSource`, so a different backend (or a fake) is a drop-in.
- **Engine.** Everything the UI reads comes through `engine.Client`, so a
  different backend (or a fake) is a drop-in. Features that need more add their
  own small interface beside it (navigation: `engine.Navigator`).
- **View-style panels.** A `Panel` may also implement optional interfaces from
  `app/navext.go`: `Fullscreen` (take the whole window instead of a box), `InPane` (draw in
  the diff pane in place of the diff, leaving the file list and the branch
  graph; the viewer and the definition picker use it: the panel gets the
  keyboard while the diff pane has focus, except `tab` and the layout keys, and
  the mouse inside the pane only; choosing a file in the list closes it) and
  `SelectionProvider` (supply the selection `Host.Selection` returns; the
  viewer also runs other features' global actions, such as `a`). The
  `Host` also implements `Locator` (file and line the reviewer is on) and
  `Geometry` (where the open panel was drawn, to map mouse positions). The
  app handles `RefreshMsg` (re-read changes and diff after an external edit;
  a non-empty `Notice` is shown as a footer error notice).
- **Pointer hover.** A `Panel` may implement `app.Hoverer` (`WantsMotion`,
  `Hover`) to follow the pointer with no button held. The view asks the
  terminal for all-motion reports only while such a panel is open, or while a
  diff is on screen and `Config.GoToDef` is set. `Config.GoToDef` is the
  go-to-definition hook the navigation feature installs; the app finds the word
  and calls it.
- **Help contexts.** Contexts registered later (with `keymap.Map.SetTitle` for
  a heading) appear in the `?` overlay automatically.

## herdr integration

`boomide herdr toggle` is the command behind Cmd+E. Bind it in herdr's
`config.toml`:

```toml
[[keys.command]]
key = "cmd+e"
type = "shell"
command = "boomide herdr toggle"

[ui.toast]
delivery = "herdr"
```

The `[ui.toast]` setting makes herdr show the toggle's failure notifications
on screen. In herdr 0.9 the default is `delivery = "off"`, and then herdr shows
no notification. The toggle writes the error to stderr and exits with status 1
with either setting.

herdr gives a shell key command `HERDR_ACTIVE_PANE_ID`, `HERDR_ACTIVE_TAB_ID`,
`HERDR_ACTIVE_PANE_CWD`, `HERDR_BIN_PATH` and `HERDR_SOCKET_PATH`; the toggle
reads them (and `HERDR_PANE_ID` when run by hand; `--pane` and `--cwd`
override). It keeps no state: it finds BoomIDE by looking for
`boomide tui --herdr-origin <pane>` among the foreground processes of the active
tab's panes.

| Situation | What the toggle does |
| :--- | :--- |
| The tab has no BoomIDE pane | Splits the active pane to the right at 50% (focused, in the directory where the pane's foreground process, the agent, works, else the pane's working directory) and starts `boomide tui --herdr-origin <active pane>` there. |
| The tab has a BoomIDE pane, focus is in another pane | Focuses the BoomIDE pane. |
| Focus is in the BoomIDE pane | Focuses the pane BoomIDE was opened from (the origin), if that pane still exists. |

The toggle focuses panes by pane id, so Cmd+E reaches BoomIDE from any pane in the
tab, and returns to the origin even after the origin pane was split or the
layout changed. If the origin pane is gone, the toggle fails and leaves focus
where it is. A key command's output is not shown, so the toggle shows every
failure as a herdr notification (visible only with the `[ui.toast]` setting
above).

When BoomIDE exits (`q`) its shell exits and herdr closes the pane; herdr moves
focus back to a neighbor. If BoomIDE fails, the pane stays until Enter so the error
can be read.

The herdr calls used (all through `herdr.CLI`, which takes a `Runner` and a
`Socket` so tests never start herdr):

| Purpose | Command |
| :--- | :--- |
| Find the tab's panes | `herdr pane list` |
| Recognize BoomIDE and read its origin | `herdr pane process-info --pane <id>` |
| Open the split | `herdr pane split <active> --direction right --ratio 0.5 --focus [--cwd <dir>]` |
| Start BoomIDE | `herdr pane run <new> "exec sh -c '<boomide> tui --herdr-origin <active>; ...'"` |
| Move focus | socket request `pane.focus` with `{"pane_id": "<id>"}`, sent to the socket named by `HERDR_SOCKET_PATH` (herdr 0.9 has no command-line way to focus a pane by id: `pane focus` moves by direction and `agent focus` takes only agents) |
| Report a failed toggle | `herdr notification show BoomIDE --body <error>` |
| Send to the agent | `herdr pane process-info --pane <origin>` (is an agent in the foreground?), then `herdr pane send-text <origin> <text>` |

### Sending to the agent

`a` needs a selection (drag, or `V` then `j`/`k`); without one the footer says
how to select. Otherwise a one-line comment box opens; Enter sends, Esc
cancels, and an empty comment sends the code alone. The origin pane receives
one bracketed paste, so newlines stay newlines and the agent does not submit:
you press Enter in the agent pane.

````text
internal/tui/app/app.go:120-124
```
the selected lines
```
the comment
````

Lines from the old (HEAD) side add `(old version)` after the range. The code
and comment are stripped of control characters first, so repository content
cannot inject escape sequences (including the paste end marker) into the agent's
terminal, and the fence grows past any backticks in the code. A message over
64 KB is refused. Outside herdr, or when the origin pane is gone, the footer
says so and nothing is sent.

BoomIDE types into the origin pane only while a coding agent is in its
foreground: Claude Code or another agent herdr recognizes (the kinds of
`herdr agent start --kind`), found by the executable's name, or the name of the
script an interpreter such as `node` runs. If the agent has exited and the pane
is back at a shell prompt, the footer says no coding agent is running there and
nothing is sent, so the code never reaches a shell. The footer asks you to
press Enter in the agent pane only after a send succeeds.

## Pull request review

`boomide tui <github-pr-url>` opens a pull request directly; `R` lists the
repository's newest 50 open pull requests (number, title, author, review state)
and Enter opens one. When GitHub has more, the list says "showing newest 50
open PRs"; there is no paging. Only GitHub is supported.

How it fits together:

- **One engine per pull request.** The opener (`tui_pr.go`) checks the pull
  request out (a worktree of the local clone when it is the same repository,
  otherwise of the workbench's known clone, otherwise a fresh clone of the head
  branch) and serves it with the same in-process engine the browser uses, so
  the diff is the merge-base diff BoomIDE already computes.
  `engine.Switch` swaps the app's client to it and back (`Leave`, or the first
  row of the `R` list), and closes the old engine. Code navigation reads
  through the same `Switch` (it forwards `engine.Navigator` to the current
  engine), so while a pull request is open the finder, search, viewer and `e`
  read its checkout; the editor's root is asked for on every use.
- **`engine.PRAPI`** (`pr.go`, `pr_http.go`, `pr_fake.go`) is its own interface,
  not part of `engine.Client`. It reuses BoomIDE's existing endpoints:
  `/api/pr/meta`, `/api/meta` (forge block), `/api/pr/existing-comments`,
  `/api/pr/comments`, `/api/pr/submit`, `/api/pr/merge-status`,
  `/api/pr/merge`. Auth is the `gh` login (or `GITHUB_TOKEN`) the engine
  already resolves. Without a token the pull request opens read-only and the
  UI shows the exact step (`gh auth login`).
- **Comments in the diff.** The one core hook is `engine.FileDiff.Notes`:
  `diffmodel` inserts note rows after the line they belong to and `diffview`
  draws them (yellow for posted comments, teal for drafts). `prreview` wraps
  the client to add them.
- **Drafts** are kept in the engine's draft store until `A` or `X` submits
  them with the chosen verdict. The result, or the forge's error, shows in the
  footer through `app.NoticeMsg`.
- **Merge.** `M` shows mergeability and the suggested message, asks for `y`,
  then merges. A pull request that cannot merge (conflicts, behind, blocked,
  draft, closed, merged) is refused with the reason.
- **Comments panel.** `C` lists the posted review comments and the drafts,
  the cursor on the one nearest the selection; `d` deletes a draft.
- **Fix with agent.** `f` opens the same panel, where Enter or `f` builds a
  `selection.Selection` for the highlighted comment's file and line and hands
  it, with the comment, to `Host.SendToAgent`: the same herdr hand-off as `a`
  (see Sending to the agent). If the send fails, the error stays in the panel.
- **Which pull request the agent is told about.** The agent works in the local
  checkout, which may be on another branch, so while a pull request is open
  every message to the agent (`a` and `f`) starts with
  `PR #N (owner:head -> base, head <short sha>)` and the path of the pull
  request's checkout, which the paths below it are relative to
  (`prreview.Session.Root`). It also says that checkout is a temporary
  read-only reference BoomIDE deletes when it leaves the pull request, and that a
  fix belongs on the head branch `owner:head` in the agent's own checkout. The
  owner is the head repository's (`headOwner` in `/api/pr/meta`), so a fork's
  branch is never mistaken for a same-named branch of the base repository.
  `Reviewer.Extend` adds this by wrapping the app's sink (`Selection.Context`);
  outside a pull request nothing is added.
- **Outdated and file-level comments.** GitHub counts a comment's `line` in its
  newest head (`commit_id`), which moves with every push, and returns
  `line: null` once a push changed the line; `original_line` is counted in the
  commit the comment was written on (`original_commit_id`). The engine keeps
  `line` as before (falling back to `original_line`), adds `outdated: true` for
  `line: null`, and adds `commitId`, `originalCommitId` and `originalLine` to
  `/api/pr/existing-comments`. The TUI's checkout stays at the head it was opened
  at, so on every read of the comments (on open, then every 60 seconds) the
  store re-decides each one against that head (`atHead`): the line is kept only
  when it is counted in the checkout's commit, else the comment is outdated for
  this checkout, at its original line. A line once known to be counted in the
  checkout's commit is kept on later reads, after GitHub has moved `commit_id`
  to a newer push. The TUI does not draw an outdated comment
  in the diff; `C` lists it as `path:N (outdated)`, and `f` sends that location
  with an "outdated comment" note naming the commit the line is in, and no
  code. A comment on a whole file is listed as `path (file)` and sent as the
  path alone (`Selection.FileOnly`), never as `path:0`.

Keys: `R` list (any view), `c` comment on the selection (diff), `C` comments
and drafts, `A` approve, `X` request changes, `M` merge, `f` fix with agent.
They are registered through the keymap, so `?` lists them.

Pull request review added one endpoint: `GET /api/tui/pr/list` (`tui_pr.go`).
px0 has no endpoint that lists a repository's open pull requests with review
state; the browser never needed one. It is a GraphQL query using the same token as the
One endpoint was added: `GET /api/tui/pr/list` (`tui_pr.go`). BoomIDE has no
endpoint that lists a repository's open pull requests with review state; the
browser never needed one. It is a GraphQL query using the same token as the
other pull request endpoints. Only the terminal UI's own engine serves it:
`serveTUIEngine` registers it on the loopback, ephemeral-port server it starts,
so the browser and workbench servers never expose it and `server.go` is
unchanged. Like the other read-only endpoints it has no Origin check.

Text that comes from the forge (titles, authors, branch names, comment bodies,
merge defaults, error messages, open progress) has its control characters
removed before the UI draws it (`engine.StripControl`), so a pull request
title cannot retitle the terminal or write its clipboard.

Known limits: a range comment anchors on its last line; comment text wraps at
100 columns; the AI merge-message endpoint is not used; there is no in-UI token
paste (the missing-token step is shown instead).

## Testing

Unit tests use `engine.Fake`; `engine`'s HTTP client is tested against
`httptest` servers, and `tui_cmd_test.go` and `tui_git_test.go` run the real
engine on temporary git repositories (with bare remotes for push and pull)
through the same HTTP client the command uses. `engine.GitFake` and the app
harness drive the git actions in `gitactions` tests. The app tests drive the
model with real key and mouse messages through a small harness that runs
commands the way Bubble Tea does.
`httptest` servers, and `tui_cmd_test.go` and `tui_nav_test.go` run the real
engine on a temporary git repository through the same HTTP clients the command
uses. The app tests drive the model with real key and mouse messages through a
small harness that runs commands the way Bubble Tea does.
