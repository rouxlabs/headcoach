# Changelog

All notable changes to headcoach. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow [Semantic Versioning](https://semver.org/).

## [Unreleased]

## [1.8.0] - 2026-12-30

Make the board yours: give any action the key you like, such as `detach = "ctrl-q"` when `Ctrl-]` is hard to type on your keyboard, and paint the boards with your own colors in a theme file.

### Added

- a `[keys]` table in the config gives the actions of the terminal board keys of your own, such as `detach = "ctrl-q"` to leave a session where `Ctrl-]` is hard to type, or `attach = ["a", "enter"]` with `open = "i"`; the help, the header and `hc help` show your keys, `hc config keys` lists every action, and a mistake is told with its line; run `hc restart` after a change of the key that leaves a session
- your own color themes, for the terminal and the web board: a file `themes/<name>.toml` next to `config.toml` sets the color of each part of the boards, from scratch or on top of a built-in theme with `extends = "nord"`, and `theme = "<name>"`, `HC_THEME` or `hc tui --theme <name>` picks it, or the Theme menu of the web board; `hc theme dump nord` prints a theme as a file to start from, see [Your own theme](README.md#your-own-theme)

### Changed

- the help, the questions and the answers of the terminal board take the text color of the theme, as the rest of the board does

## [1.7.0] - 2026-12-28

Stay on the board while you work in a session: with `embed = true`, `a` opens the session inside the board's frame, and `Ctrl-]` comes back. Put your own tools next to your tasks: each `[[plugins]]` entry of the config adds a tab that runs a command, such as a log or a music player. `Ctrl-\` now opens the recent tasks over whatever the board shows.

### Added

- `[[plugins]]` in the config, each with a `name` and a `command`, adds tabs to the terminal board: a tab draws its command live inside the board's frame while `[` and `]` still switch tabs, `a` or `enter` enters it, and `Ctrl-]` gives the keys back to the board; the command starts at the first visit of its tab, runs on when the tab is left, starts again when it has left by itself, and ends with the board; an optional `status` command shows its first line on the tab
- `graphics = true` in a `[[plugins]]` entry passes the images its command draws with the kitty graphics protocol on to your terminal, such as kitty; the command finds `HC_GRAPHICS=kitty` in its environment; in tmux, set `allow-passthrough on`
- `enter = true` in a `[[plugins]]` entry enters the plugin as soon as the board lands on its tab, without `a`; press `Ctrl-]` before `[` or `]` to walk on
- `key = "f2"` in a `[[plugins]]` entry gives the plugin a key that enters it from every view of the board, a session in the frame, another plugin and a line you are typing included, and goes back to where you were when pressed again
- with `mouse = true`, a click on a tab of the terminal board goes to it, a click on a key the header shows presses it, and a click on `<ctrl-]>` under a frame acts as the key
- `embed = true` in the config shows the session `a` enters inside the terminal board's frame, under the header and above the bottom line, instead of handing it the whole terminal; the header shows the session's task, profile, repo and branch, Claude Code's status line and mode line move into the frame's borders, and `Ctrl-]` comes back to the board

### Changed

- `tab` and `Ctrl-\` on the terminal board open the recent tasks in a box over the board, the size of the popup a session opens them in, instead of on a blank screen
- `Ctrl-\` opens the recent tasks in every view of the terminal board: over a session or a plugin in the frame, which no longer get the key, over the help, a question, the detail of a task or a line you are typing; a box that waits for a key is closed first

## [1.6.0] - 2026-12-22

See only one profile's tasks: the board gets a tab per profile, `[` and `]` on the terminal board or a click on the web board. A task can say what drives it, a merge request, a todo, an open question or the tasks it leads, and `tracked` marks the ones that say nothing. With `spotify = true` the terminal board shows the track Spotify plays and steers it with `<`, `=` and `>`, or a click on its buttons with `mouse = true`.

### Added

- a task can say what drives it: a merge request (`mr`), a todo (`todo`), an open question (`guide`) or the tasks it leads (`lead`), with a link to it; set it with `hc new --kind todo --ref <link>` or `hc kind <task> mr <link>`, see it in the KIND column of the terminal board, shown by default once `tracked` is set and from `C` otherwise, and as a badge on the web board, and add `tracked = ["work"]` to the config to have the tasks of that profile that say nothing marked `untracked`
- a tab per profile on the terminal and the web board, for a board that runs sessions from several profiles: `All` shows everything, a profile's tab only its tasks and the tasks they drive or that drive them; press `[` and `]` on the terminal board, click a tab on the web board, or run `hc ls -p work`; the counts at the top follow the tab, and both boards open on the tab you picked last
- `spotify = true` in the config shows the track Spotify plays at the bottom right of the terminal board, with a small equalizer that moves while it plays, and `<`, `=` and `>` go to the previous track, play or pause, and go to the next, without leaving the terminal
- with `mouse = true` too, the Spotify corner of the terminal board ends with the buttons `◀◀`, `▮▮` and `▶▶`: a click goes to the previous track, plays or pauses, or goes to the next

## [1.5.0] - 2026-12-19

Talk to your board: mark one task as the master with `hc master <task>`, then `hc talk` speaks to it and prints its answer, from a phone or a push-to-talk key too. The web board answers a session's questions with buttons, turns links into links and folds Parked and Done; tasks take the names Claude Code gives them, Done empties itself after 12 hours, and the terminal board opens the tasks a task names. This release also closes the gaps a security read of the code found: run `hc update` and nothing else is needed.

### Added

- the web board turns URLs into links that open in a new tab, bare ones included
- the web task panel answers an `AskUserQuestion` dialog with a card: a button per option, checkboxes for a multi-select question, an Other field and one Send, also `POST /api/tasks/<id>/answer`, which from a session works only on the tasks it drives
- one task can be the master, the task you talk to by voice: `hc master <task>` sets it, `hc master off` takes it off, the board and `hc ls` mark it ◆, the web board tags it `master`, and a `/clear` keeps it on the session
- `hc talk "<text>"` says something to the master and prints what it says back until its turn ends, and `hc talk --follow` prints all it says; `POST /api/talk` and the `GET /api/talk/events` stream let a phone or a push-to-talk key do the same, the answer read aloud, a `heard` event telling where the answer to your words starts; it refuses when something covers the master's prompt, and says when your words were not delivered
- an open task on the terminal board underlines the ids of the tasks it names, such as the tasks a coordinator says it created: `tab` picks one, `enter` opens it on the board, Done tasks too, and with `mouse = true` in the config a click opens it
- `hc ls --orphans` lists the sessions of the board's tmux that belong to no task, such as one whose task was deleted, and `hc rm --orphans` ends them
- `x` on the board, then `k` in place of `y`, deletes a task and ends its sessions in the board's tmux, and those of the tasks under it
- `done_hide_after` in the config hides a task that stays in Done longer, `12h` by default, as `h` does: `0` keeps them all in sight, and a pinned task stays

### Changed

- a task whose change has shipped moves to Done without the review queue open: the daemon looks at the tasks in Review every 45 seconds, and still asks `gh` or `glab` at most every 2 minutes, only while the pull request is open
- the web board folds `Parked` and `Done` to their name and count, in its columns, its list and on a phone: a tap opens one, and that browser keeps it open
- a task left in `Needs me` moves to `Parked` once its last session ends, its question kept as its last line: it used to stay there for good, marked closed; `s` or a reply resumes it as before. One you moved there yourself, or the run of a schedule, stays
- the task a `/clear` opens shows on no board, nor in `hc ls`, until its first prompt names it, and goes if its session ends before: each `/clear` used to leave a `Cleared session` card in `Backlog` for good
- a task takes the name Claude Code gives its session, the one `/rename` sets or else the one its model writes, unless you named it in hc: the board, `hc ls` and the web board show it, and the task's first prompt stays in its detail

### Fixed

- a request that crashed inside the daemon left the board stuck until a restart: every other request waited for good
- `hc install` keeps its copy of your Claude Code settings, `settings.json.hc-backup`, readable by you only, an older copy too: the settings may hold API keys, and the copy was open to the other accounts of the computer. A `config.toml` or a `settings.json` it creates is yours only as well
- `hc service install` on Linux leaves out of the systemd unit an environment value with a newline, which could add a line of its own to the unit, and keeps a `%` or a `$` as text
- the daemon takes from a hook only a tmux pane id and an absolute socket path: a pane ending in `;` would have ended the tmux command the daemon ran with it, and started another
- the hooks and the status line script send the token only to a daemon on this computer, as `hc` does: an `HC_URL` naming another host gets the event without it
- `hc update` prints the release notes without the escapes a terminal acts on, stays on https when GitHub redirects the download, stops a download past 256 MiB, takes from `SHA256SUMS` only a real SHA-256, and writes the new binary to disk before it replaces the old one
- a device that sent a request slowly, such as a phone on a weak connection, held up every other client of the board until it was done
- the daemon warns in its log when `host` makes it serve plain HTTP beyond this computer and a tailnet: what a phone sends, its cookie too, would cross that network as it is
- `hc reply` and `hc talk` reach a session again once Escape took its dialog down: they no longer say it shows a dialog when its prompt is back on screen
- a session killed or crashed is closed within a minute, as its end would have closed it: it used to stay open on the board

## [1.4.0] - 2026-11-30

Only you reach your board now. Another account on the computer, another website or a proxy to the port needs a pairing, and a session can no longer act on a task it does not drive: its keys, slash commands and resets go only to the tasks under it. Nothing to do after `hc update`; a browser the board cannot place, such as a Windows one for hc in WSL, logs in once with `hc open`. The board's files are readable by you only, and agents' text can no longer rewrite your terminal.

### Changed

- the daemon lets in only the programs that run as you, the token or a paired device: `hc`, the hooks and the status line send the token the daemon writes in `~/.local/state/headcoach/token`, readable by you only; before, another account on the computer, or a proxy to the port, reached the board without pairing. Nothing to do after `hc update`: an `hc` or a hook without the token still works. A browser the daemon cannot place, such as a Windows one for hc in WSL, logs in once with `hc open`, and shows in `hc devices` as `browser`
- from a session, `hc reply` sends a slash command, such as `/clear` or `/deploy now`, only to the tasks that session drives: it would run as if you typed it, label or not; `/compact` still goes to any session, and `hc new` and a schedule take a command followed by words, which carry the label
- a schedule that another session adds or changes starts each run with that session's label, as `hc new` does, so the run never takes the prompt for your words
- `hc keys` from inside a session works only on the tasks that session drives, at any depth: keys carry no label and could answer another session's permission prompt; `hc reply` still goes between any two tasks, and your own keys go anywhere. From a session, `hc reset`, `hc link` and `hc unlink` act only on its own task or one it drives
- `hc ask` runs Claude Code with no tools and no MCP server: a transcript may hold text written to steer an agent; a Claude Code too old for that says to run `claude update`
- `hc ls`, `hc show`, the terminal board and the other commands drop the control characters of titles and of what agents wrote, which could rewrite your terminal or set its clipboard; newlines and tabs stay
- `hc reply`, and the updates a coordinator gets from its tasks, type no control character into a session: one could end the paste early and send the rest as keys
- the board's state, `~/.local/state/headcoach`, its database, log and handoffs are readable by you only; the daemon closes them when it starts, they were open to the other accounts of the computer
- no other website can show the web board inside its own page to lure a click, and the board loads no image from another site, such as one an agent's markdown names
- a paired device that does not reach the board for 90 days is unpaired on its own: a phone you use keeps working, the token of one left in a drawer stops
- the review queue asks `gh` or `glab` only about a pull request of the task's own remote, or, without a remote, one on github.com or gitlab.com: a link in a transcript could send them to any host

## [1.3.0] - 2026-11-28

Go back to a session you were in with one key: inside a session, `Ctrl-^` jumps to the last one and `Ctrl-\` lists the last ten, and `tab` lists them on the board. A `/clear` now starts a fresh task, deleting a task takes the tasks it drives along, and the web board shows where each session runs and takes the terminal board's themes.

### Added

- the web board marks where a live session runs, `hc` for the board's tmux, `tmux` for yours or `herdr`, on its card, its list row and its panel
- the web board shows the profile of a task as a pill of its own and in the task panel, and its repo in bold
- the web board takes the themes of the terminal board: it starts with the one `theme` sets, and its Theme menu picks another for that browser
- `tab` on the board, or `Ctrl-\` inside a session of the board's tmux, lists the last 10 tasks you entered, the latest first, and `enter`, `a` or the number of one goes back to it; `Ctrl-^` inside a session goes straight back to the last one, the way `Ctrl-Tab` goes back to a browser tab; `hc switch` lists them from any terminal

### Changed

- a `/clear` you type closes the task as `Done` and starts a new one in `Backlog`, named by its first prompt: the board used to keep the old card, its title and its state, for an empty session; `hc reset` and a compaction still keep the task, and a session in a Herdr pane now keeps it across a compaction too
- a window too narrow for six columns, but wider than a phone, scrolls the web board's columns sideways instead of stacking them, so each stays a drop target
- deleting a task deletes the tasks it drives too, at any depth: `x` and the web board's Delete say how many go with it, `hc rm` prints it, and `X` takes them along when its 10 minutes are up; they used to stay on the board, at the top

### Fixed

- sessions in the board's tmux no longer inherit the environment of the terminal that first started it, such as the `HERDR_*`, `DIRENV_*` and `CLAUDE_*` variables of a Claude Code session in a Herdr pane, and a server already started that way is cleaned before the next session opens
- a session in tmux is no longer recorded with the Herdr pane that tmux was started from, where a reply could land once its tmux pane closed
- the `Needs you` label in the web task panel was orange on orange
- the terminal of a question in the web task panel showed its first lines, it now shows its last ones unless you scrolled up in it
- the web board scrolled under an open task panel on a wide screen

## [1.2.0] - 2026-11-26

Sessions you start in a [Herdr](https://herdr.dev) pane now show on the board, and you answer them from the board or your phone like any other. The web board also fits a phone, and headcoach has a website: [headcoach.rouxlabs.dev](https://headcoach.rouxlabs.dev).

### Added

- a session you run in a Herdr pane takes `hc reply` and `hc keys` there, through `herdr agent prompt` and `herdr agent send-keys`, `a`, `hc attach` and the phone enter it with `herdr agent attach`, and the board never resumes it while Herdr runs it: a reply used to start a second `claude` on the same conversation in the board's tmux

### Changed

- the web board fits a phone: one list grouped by state with `Needs me` first, a full-screen task panel whose reply box and keys stay above the keyboard, and 44px buttons

## [1.1.1] - 2026-11-25

headcoach has a new home on GitHub. Nothing changes on your board.

### Changed

- headcoach moved to `github.com/rouxlabs/headcoach`: install with `go install github.com/rouxlabs/headcoach/cmd/hc@latest`, and `hc update` or `u` on the board finds the new releases on its own

## [1.1.0] - 2026-11-25

A task can now drive other tasks: it hands them work, and the board tells it when one stops or needs you. The board also gets a fuzzy filter, pins, an order by idle time, and a delete on a timer.

### Added

- a message `hc reply` sends from inside a session starts with its sender, such as `[from task 1a2b3c4d]`, so the other session never takes it for your words; `hc show`, the detail and the web board name the sender too
- `hc new --parent <task>`, `hc link` and `hc unlink` put a task under the one that drives it; the board, `hc ls` and the web list draw the tree in the TASK column, in a color per tree, and `self` names the task of the session hc runs in
- a task hears from the tasks it drives without polling: when one stops in `Needs me`, `Review`, `Done` or `Parked`, the board types a line about it into the parent's session once the parent can hear it; `hc inbox` lists them
- each task can keep a handoff file, where the work stands, outside the checkout: `hc handoff` prints it, `hc show` and the boards sum it up, and `hc reset` clears a task's context and points the fresh one at it
- `hc team`, `w` on the board, and the web detail show what a task drives: each task under it, where it stands, and what waits on you among them
- while you type the filter, the up and down arrows move the cursor, so you pick a task without leaving the line
- `o` on the board orders the tasks by idle time too, the most recently active first; so do `hc ls --sort idle` and the web board's Sort menu
- `P` pins a task to the top of the board with its sub-agents and the tasks it drives, whatever the order, a second pin under the first; `hc pin` and `hc unpin` do the same, and so does Pin to top in the web board's task panel
- `X` deletes a task from the board 10 minutes later, without a question; the ⏱ column counts down with a `✗`, and `X` again keeps the task
- the first board you open shows how it works, once: `a` enters a session, `Ctrl-]` comes back to the board

### Changed

- `/` filters the board with a fuzzy match: `hcfz` finds "headcoach fuzzy filter", and the cursor goes to the task that fits best
- `a`, which enters a session, comes first in the keys at the top of the board and in its help

## [1.0.0] - 2026-11-23

The first public release of headcoach. `hc` puts every Claude Code session on one board, in the terminal and in the browser, so you see what each agent does, what waits on you, and what it costs.

### Added

- every Claude Code session becomes a task the moment you send its first prompt, in `Running`, `Waiting`, `Needs me`, `Review`, `Parked` or `Done`
- a turn that ends on a question, or asks for your go such as `Reply "go"`, goes to `Needs me`, a plan or a change not committed, pushed or merged goes to `Review`
- a task in `Done` stays on the board, dimmed, until `h` hides it; `d` shows the hidden ones
- each task shows its context, tokens, cost at API prices, model, effort level and persona, with its sub-agents and background commands under it
- the top of the board shows the 5 hour and 7 day usage limits of each account
- `enter` opens a session, `a` enters it and `Ctrl-]` comes back, `q` asks about it without interrupting it, `r` replies to it
- `n` starts a task: its folder with tab completion, its profile, then its title; `c` copies one, `A` adopts a session from your own tmux
- `R` opens the review queue, `S` the schedules, `C` the columns, `v` selects several tasks to delete, move, park or hide at once, `?` lists every key
- schedules start a task with the same prompt at a time of day, or on a cron expression; a run replaced by the next one goes to `Done` hidden
- a task can carry a timer, and closes itself when it runs out
- the web board, `hc open`, shows the same tasks in one column per state, and `hc pair` lets a phone reach it
- `hc` commands do the same from a shell: `hc ls`, `hc new`, `hc ask`, `hc reply`, `hc show`, `hc review`, `hc limits`
- `hc update`, or `u` on the board, installs the latest release, checked against its `SHA256SUMS`
- four themes: `terminal`, `bright`, `nord` and `k9s`

[Unreleased]: https://github.com/rouxlabs/headcoach/compare/v1.8.0...HEAD
[1.8.0]: https://github.com/rouxlabs/headcoach/compare/v1.7.0...v1.8.0
[1.7.0]: https://github.com/rouxlabs/headcoach/compare/v1.6.0...v1.7.0
[1.6.0]: https://github.com/rouxlabs/headcoach/compare/v1.5.0...v1.6.0
[1.5.0]: https://github.com/rouxlabs/headcoach/compare/v1.4.0...v1.5.0
[1.4.0]: https://github.com/rouxlabs/headcoach/compare/v1.3.0...v1.4.0
[1.3.0]: https://github.com/rouxlabs/headcoach/compare/v1.2.0...v1.3.0
[1.2.0]: https://github.com/rouxlabs/headcoach/compare/v1.1.1...v1.2.0
[1.1.1]: https://github.com/rouxlabs/headcoach/compare/v1.1.0...v1.1.1
[1.1.0]: https://github.com/rouxlabs/headcoach/compare/v1.0.0...v1.1.0
[1.0.0]: https://github.com/rouxlabs/headcoach/releases/tag/v1.0.0
