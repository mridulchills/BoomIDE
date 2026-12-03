# Terminal UI (`px0 tui`)

`px0 tui [directory]` reviews a repository's changes inside a terminal pane
instead of a browser window: a changed-files list on the left, a color-coded
diff on the right. It is built for reading what a coding agent changed and
moving around the code; it never edits files.

The terminal UI is a client of the same engine the browser UI uses. It lives
entirely under `internal/tui/` plus one small command file (`tui_cmd.go`) and a
short `tui` dispatch in `main.go`. Nothing under `web/` is touched, so syncing
from upstream stays conflict-free.

## How it reaches the engine

`px0 tui` starts the engine in-process on a loopback ephemeral port
(`startTUIEngine` in `tui_cmd.go`: the same `NewServer` the browser uses, bound
to `127.0.0.1:0`) and hands the UI one thing: its base URL. The UI talks to it
over px0's existing JSON API:

| Need | Endpoint |
| :--- | :--- |
| Workspace name, git availability, scan-ready flag | `/api/meta` |
| Changed files, staged flags, branch, ahead/behind | `/api/git/refresh`, `/api/git/stream` (SSE `git-status`) |
| A file's diff against `HEAD` | `/api/diff` |
| Contents of an untracked file (rendered all-added) | `/api/raw` |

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
- `/api/diff` is working tree against `HEAD`. A file that is staged and then
  edited again appears in both the Staged and Unstaged groups, and both show
  that combined diff. Separate index-vs-HEAD and worktree-vs-index views need an
  engine endpoint and belong with the staging work.

## Package map

Each package has a small surface and tests plus a benchmark (`make verify`).

| Package | Responsibility |
| :--- | :--- |
| `internal/tui/engine` | The `Client` interface (`Meta`, `Changes`, `Diff`, `Subscribe`), the plain data it returns, the HTTP implementation, and `Fake` for tests. The only package that knows about HTTP. |
| `internal/tui/diffmodel` | Pure data: aligns a file's rows into side-by-side pairs and a unified list, with word-level spans for the intra-line highlight. |
| `internal/tui/theme` | Catppuccin Mocha palette and the diff tints derived from it (line wash, stronger word emphasis, selection, hunk header). |
| `internal/tui/keymap` | Central data-driven key table: contexts, actions, bindings, canonical key names (`cmd` is `super`), and help generation. |
| `internal/tui/selection` | The `Selection` value (path, side, line range, text) and the `Sink` interface with a no-op default. |
| `internal/tui/diffview` | Draws a `diffmodel.Model` into exactly-sized rows for the viewport only, maps screen positions to rows/sides, and extracts a `Selection`. |
| `internal/tui/filelist` | The same for the file panel: grouping, cursor movement, scrolling, hit testing. |
| `internal/tui/app` | The Bubble Tea model: layout, input, live refresh, overlay panels. |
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
  started in, so its line range always matches its text.
- **Keyboard.** `q` quits, `?` shows help generated from the keymap. Single
  letters inside lists: `j`/`k` move, `g`/`G` jump, `n`/`N` hunks, `V` selects
  lines, `v` toggles unified, `tab` switches focus, `[`/`]` step through files.
- **Kitty keyboard protocol.** The view requests keyboard enhancements, so
  terminals that report them (Ghostty) deliver Cmd chords as `super+<key>`;
  other terminals keep working with single keys.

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
  `ClosePanel`, `SendSelection`.
- **Selection and sink.** The selection is a plain value
  (`selection.Selection{Path, Side, StartLine, EndLine, Text}`) produced by a
  mouse drag or by `V` on the keyboard. `selection.Sink` receives it through
  `Host.SendSelection`; the default `selection.Noop` discards it, and a later
  integration implements the interface to forward it to an agent.
- **Engine.** Everything the UI reads comes through `engine.Client`, so a
  different backend (or a fake) is a drop-in.

## Testing

Unit tests use `engine.Fake`; `engine`'s HTTP client is tested against
`httptest` servers, and `tui_cmd_test.go` runs the real engine on a temporary
git repository through the same HTTP client the command uses. The app tests
drive the model with real key and mouse messages through a small harness that
runs commands the way Bubble Tea does.
