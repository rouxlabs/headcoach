<h1 align="center"><img src="docs/logo.svg" alt="headcoach" width="560"></h1>

<!-- The README of headcoach: what it does, how to install and use it. -->

[![ci](https://github.com/rouxlabs/headcoach/actions/workflows/ci.yml/badge.svg)](https://github.com/rouxlabs/headcoach/actions/workflows/ci.yml)
[![release](https://img.shields.io/github/v/release/rouxlabs/headcoach)](https://github.com/rouxlabs/headcoach/releases/latest)
[![license](https://img.shields.io/github/license/rouxlabs/headcoach)](LICENSE)

Coach a team of Claude Code agents: one board for every session, in the terminal and in the browser.

The website: [headcoach.rouxlabs.dev](https://headcoach.rouxlabs.dev)

![The terminal board: entering a session, replying to the agent and coming back with Ctrl-\], a coordinator and the tasks it drives, the fuzzy filter, the coordinator view, a handoff in the details, a pin, the review queue, the schedules, a task lighting up as it moves to Done, and a delete in 10 minutes](docs/demo.gif)

The same board in the browser:

![The web board: one column per state, each task tagged with the coordinator that drives it](docs/web.png)

## What it does

- every Claude Code session becomes a task on the board the moment you send its first prompt
- a task takes the name Claude Code gives its session, the one `/resume` shows: the one `/rename` set, else the latest its model wrote, else its first prompt; a title you give in hc, with `t`, `hc new -t` or a schedule, stays; the details, `hc show` and the web panel keep the first prompt
- a `/clear` you type closes the task as `Done` and starts a new one in `Backlog`, named by its first prompt; a compaction keeps the task, and so does `hc reset`
- that new task shows on no board until its first prompt, and goes if its session ends before
- each task shows its state: `Backlog`, `Running`, `Needs me`, `Review`, `Parked` or `Done`
- `Waiting` is a running task that waits on its sub-agents or background jobs
- a turn that ends on a question, or on an ask such as `Reply "go"` outside a plan, goes to `Needs me`
- a turn that leaves a plan waiting for your go, or a change not committed, pushed or merged yet, goes to `Review`
- any other finished turn goes to `Done`; an open board lights the task up green for a few seconds, then greys it
- a task left in `Needs me` moves to `Parked` once its last session ends, its question kept as its last line; `s` or a reply resumes it; one you moved there yourself, or the run of a schedule, stays; a task in `Review` stays there
- each task shows its context window, its tokens and its cost at API prices
- sub-agents and background commands show up under their task
- a task can drive other tasks: they show up under it, see [Coordinators](#coordinators)
- you talk by voice to one task, the master, from a phone or a desktop push-to-talk, and it answers in a few spoken sentences, see [Talk by voice](#talk-by-voice)
- a session or a sub-agent that loads a persona skill, such as `/reviewer`, shows it in the PERSONA column
- the top of the board shows how much of your 5 hour and 7 day limits is used, see [Limits and cost](#limits-and-cost)
- you enter a session with one key, leave it with another, and it keeps running
- you go back to a session you were in lately with `tab` on the board, or `Ctrl-\` from any view of it and from inside a session of the board's tmux, and straight to the last one with `Ctrl-^`, the way `Ctrl-Tab` goes back to a browser tab
- you ask a question about a session without interrupting it
- you pin a task to the top of the board, with its sub-agents and the tasks it drives, whatever the order
- a task can carry a timer, and closes itself when it runs out
- a task or a schedule can pick the model and the effort level its sessions start with
- the review queue shows what waits on you in Review, and how big each change is
- a task can say what drives it: a merge request, a todo, an open question, or the tasks it leads, see [What drives a task](#what-drives-a-task)
- with two profiles or more, a tab per profile shows only its tasks, on the terminal and the web board, see [Profile tabs](#profile-tabs)

## Requirements

- macOS or Linux
- Claude Code
- tmux
- `curl`
- [Herdr](https://herdr.dev), only for sessions you run in it
- Go 1.25 or later, only to build from source

## Install

Download the binary for your machine, macOS or Linux, Intel or ARM, check it, and install it:

```sh
os=$(uname -s | tr A-Z a-z); arch=$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')
url=https://github.com/rouxlabs/headcoach/releases/latest/download
cd "$(mktemp -d)" && curl -fsSL -O "$url/hc-$os-$arch" -O "$url/SHA256SUMS"
shasum -a 256 -c SHA256SUMS --ignore-missing && mkdir -p ~/.local/bin && install -m 755 "hc-$os-$arch" ~/.local/bin/hc
```

- `~/.local/bin` must be in your `PATH`
- `hc update` installs the next releases the same way; it talks to GitHub only when you run it
- with Go: `go install github.com/rouxlabs/headcoach/cmd/hc@latest`
- from source: `git clone https://github.com/rouxlabs/headcoach.git && cd headcoach && make install`

Then:

- `hc hooks install` connects Claude Code to the board
- `hc service install` starts the daemon now and at every login
- `hc` opens the board; the first one shows how it works, once

## Keys

| Key | Action |
|---|---|
| `j` `k`, arrows | move the cursor; `g` `G` go to the top or the bottom, `pgup` `pgdn` move a page |
| `a` | enter the session, `Ctrl-]` comes back; on a sub-agent, its main session; with `embed = true` the session shows inside the board's frame |
| `tab` `ctrl-\` | recent tasks, in a box over the board: the last 10 you entered, the latest first; `tab` moves, `enter`, `a` or the number enters one, see [Recent tasks](#recent-tasks) |
| `enter` | open the session: details, history, log |
| `tab` | in an open session, pick in turn the ids of the tasks it names, such as those a coordinator created, Done ones too: `enter` opens the one picked, `shift+tab` goes back, `esc` stops; with `mouse = true`, a click opens one |
| `q` | ask about the session without touching it |
| `r` | reply to the session; on a question, the answer goes in its "Type something" option |
| `n` | new session: its folder, its profile, then its title; `tab` lists the folders |
| `c` | copy: a new session in the same folder, with the same profile |
| `t` | rename; that title stays, whatever Claude Code names the session |
| `A` | adopt a session from your own tmux |
| `S` | schedules |
| `R` | review queue: what waits on you in Review, `o` opens its pull request or its diff |
| `w` | coordinator view: the tasks this one drives, or its parent drives, where each stands, and what waits on you; `enter` shows one on the board |
| `C` | columns: `space` shows or hides one, `J` and `K` move it, `r` goes back to the default; the board keeps them after a restart |
| `s` | start or resume |
| `p` | park: close the session, keep it for later |
| `m` | move to another state |
| `o` | order by state, idle time, cost, tokens or context |
| `P` | pin to the top, in any order, with its sub-agents and the tasks it drives, its title marked ▲; a second pin goes under the first, and a task under a parent goes first among its parent's tasks; `P` again unpins; a pin stays until you take it off, in Done too |
| `[` `]` | previous or next tab: `All`, then one per profile, see [Profile tabs](#profile-tabs), then one per `[[plugins]]` entry, see [Configuration](#configuration) |
| `/` | fuzzy filter by title, repo or task id: `hcfz` finds "headcoach fuzzy", the cursor goes to the best fit, the arrows move it as you type |
| `:` | command line: `update` installs the latest release, `restart` restarts the daemon, `columns` opens the columns, `help`, `q` |
| `u` | update: install the latest release, after its notes and a yes |
| `h` | hide a Done task, or show a hidden one again; a Done task stays on the board, dimmed, until you hide it or `done_hide_after` passes, see [Configuration](#configuration) |
| `d` | show or hide the hidden Done tasks |
| `x` | delete from the board, with the tasks under it; `k` in place of `y` ends their sessions in the board's tmux too, never one in yours or in Herdr |
| `X` | delete from the board in 10 minutes, without a question; `X` again keeps it |
| `v` | select: `space` ticks tasks, then `x`, `m`, `p` or `h` deletes, moves, parks or hides all of them after one y / n, `esc` leaves |
| `<` `=` `>` | previous track, play or pause, next track of Spotify, with `spotify = true` in the config; with `mouse = true` too, a click on `◀◀`, `▮▮` or `▶▶` at the end of the bottom line does the same |
| `?` | help |
| `Q` | quit |

These are the default keys: [Your own keys](#your-own-keys) changes them.

## Your own keys

A `[keys]` table in the config gives an action another key, or several. On a German keyboard, where `Ctrl-]` is hard to type:

```toml
[keys]
detach = "ctrl-q"
attach = ["a", "enter"]
open = "i"
```

- a key is a character such as `a`, `A` or `ö`, `f1` to `f12`, `ctrl-` and a letter or one of `]`, `\`, `^` and `_`, or a name: `enter`, `esc`, `tab`, `space`, `backspace`, `delete`, `insert`, `up`, `down`, `left`, `right`, `home`, `end`, `pgup`, `pgdown`, `shift-tab`, and `shift-` or `ctrl-` with an arrow, `home` or `end`
- the keys you give replace the default ones, `[]` leaves the action without a key; an action you do not name keeps its default
- the help, the header, the lines under a frame and `hc help` show your keys
- `hc config keys` lists every action with the keys it has now
- a mistake stops `hc` with the line of the config and the key: an action that does not exist, a key that does not, or one key for two actions of the same view, plugin keys included
- `detach`, `recent_anywhere`, `last_task` and `quit_anywhere` work while you type: they take `f1` to `f12` or a `ctrl-` key only, and a session no longer gets the key
- `detach` leaves a session wherever it shows: in the board's frame, in the whole terminal, with `hc attach`, in the board's tmux and in Herdr
- the daemon gives the board's tmux its keys: run `hc restart` after a change of `detach`, `recent_anywhere` or `last_task`, and the sessions already open take them
- with `detach = "ctrl-q"`, `ctrl-q` on the board itself still quits, unless `quit_anywhere` gets another key
- fixed: `ctrl-c` quits the board, the numbers pick a recent task, and the line you type in keeps `enter`, `esc`, `tab` and the arrows; a session in your own tmux is left with the keys of that tmux

| Action | Default | What it does |
|---|---|---|
| `down` | `j` `down` | move the cursor down |
| `up` | `k` `up` | move the cursor up |
| `top` | `g` `home` | go to the top |
| `bottom` | `G` `end` | go to the bottom |
| `page_down` | `pgdown` `space` | move a page down |
| `page_up` | `pgup` | move a page up |
| `half_page_down` | `d` `ctrl-d` | move half a page down in an open task |
| `half_page_up` | `u` `ctrl-u` | move half a page up in an open task |
| `attach` | `a` | enter the session, or the plugin |
| `detach` | `ctrl-]` | leave the session, or the plugin |
| `recent` | `tab` | recent tasks, from the table or the tab of a plugin |
| `recent_anywhere` | `ctrl-\` | recent tasks, from every view and from a session |
| `last_task` | `ctrl-^` `ctrl-tab` | from a session, go straight back to the last task |
| `open` | `enter` | open the task: details, history, log; in the other views, show it on the board |
| `reply` | `r` | reply to the session |
| `ask` | `q` | ask about the session |
| `rename` | `t` | rename the task |
| `move` | `m` | move the task to another state |
| `park` | `p` | park the task |
| `adopt` | `A` | adopt a session from your own tmux |
| `start` | `s` | start or resume the session |
| `new` | `n` | new task, or new schedule |
| `copy` | `c` | new task in the folder of this one |
| `delete` | `x` | delete the task, or the schedule |
| `delete_later` | `X` | delete the task in 10 minutes, or keep it |
| `select` | `v` | select mode |
| `tick` | `space` | tick a task in select mode, show or hide a column |
| `filter` | `/` | filter the tasks |
| `clear` | `esc` | clear the filter, leave select mode, stop picking task ids |
| `previous_tab` | `[` | previous tab |
| `next_tab` | `]` | next tab |
| `command` | `:` | command line |
| `update` | `u` | install the latest release |
| `order` | `o` | change the order of the tasks |
| `pin` | `P` | pin or unpin the task |
| `hide` | `h` | hide a done task, or show it again |
| `show_done` | `d` | show or hide the hidden done tasks |
| `schedules` | `S` | schedules |
| `review` | `R` | review queue |
| `team` | `w` | coordinator view, and back |
| `columns` | `C` | columns, and back |
| `previous_track` | `<` | previous track |
| `play_pause` | `=` | play or pause |
| `next_track` | `>` | next track |
| `help` | `?` | help |
| `quit` | `Q` | quit the board |
| `quit_anywhere` | `ctrl-q` | quit the board from every view, but a session or a plugin |
| `back` | `esc` `q` | close a view, a list or a question |
| `choose` | `enter` | take what is under the cursor of a list, or the task id picked |
| `next_task` | `tab` `ctrl-n` | next recent task |
| `previous_task` | `shift-tab` `ctrl-p` | previous recent task |
| `next_link` | `tab` | pick the next task id in an open task |
| `previous_link` | `shift-tab` | pick the previous task id in an open task |
| `yes` | `y` | yes to a question |
| `no` | `n` | no to a question |
| `end_sessions` | `k` | yes to a delete, and end the sessions too |
| `pause` | `space` `p` | pause or resume a schedule |
| `catch_up` | `c` | catch-up of a schedule on or off |
| `run_now` | `r` | run a schedule now |
| `open_change` | `o` | open the change of a task in the review queue |
| `move_down` | `J` `shift-down` | move a column down |
| `move_up` | `K` `shift-up` | move a column up |
| `reset` | `r` | back to the default columns |

## Commands

- `hc ls` lists the sessions and the limits
- `hc ls --sort cost` puts the most expensive session first, `--sort idle` the most recently active one
- `hc ls -p work` lists only the tasks of the `work` profile, see [Profile tabs](#profile-tabs); `--json` too
- `hc ls --orphans` lists the sessions of the board's tmux that belong to no task, such as one whose task was deleted, `hc rm --orphans` ends them, from you only, not from a session; `hc ls` says when there are some
- `hc new -s "<prompt>"` starts a session in the current directory
- `hc attach <id>` enters a session
- `hc switch` lists the tasks you entered, the latest first, and enters the one you pick
- `hc ask <id> ["<question>"]` answers a question about a session, or summarises it, from a run of Claude Code with no tools and no MCP server
- `hc reply <id> "<text>"` sends a message to a session; from another session, it says who sent it, see [Coordinators](#coordinators)
- on a question, `hc reply` types the answer in its "Type something" option and submits it; a dialog without one refuses it
- a dialog of several questions takes one reply per question, then its own submit step: `hc keys <id> Enter`
- `hc keys <id> <key>...` presses keys to answer a dialog, such as `Down Enter`
- the web task panel shows an `AskUserQuestion` dialog as a card: a button per option, checkboxes on a multi-select question, an Other field and one Send, a lone single-select question goes with one tap
- the card presses the keys itself and stops when the terminal shows something else than it expects, the terminal stays under Terminal
- `POST /api/tasks/<id>/answer` with `{"answers": [{"options": [1]}, {"options": [0, 2], "text": "mango"}]}` does the same from a script, options counted from 0; from a session, only in the tasks it drives
- in Herdr the card picks options only, own answers go through the terminal
- `hc show <id>` prints a session and the end of its log
- `hc new --timer 10m "<prompt>"` gives a task a timer, see [Timers](#timers)
- `hc new --model sonnet --effort low "<prompt>"` picks the model and the effort level, see [Model and effort](#model-and-effort)
- `hc new --kind todo --ref <url> "<prompt>"` and `hc kind <id> <kind> [<url>]` say what drives a task, see [What drives a task](#what-drives-a-task)
- `hc new --parent <id> "<prompt>"`, `hc link <id> <parent>` and `hc unlink <id>` put a task under the one that drives it, see [Coordinators](#coordinators)
- `hc inbox [<id>]` lists what a task heard from the tasks it drives
- `hc handoff [init | path] [<id>]` prints a task's handoff file, `hc reset <id>` starts it again from there
- `hc team [<id>]` shows the tasks a task drives, where each stands, and what waits on you among them
- `hc rm <id>` deletes a task from the board, with the tasks under it; the Claude sessions stay, unless `--kill` ends those in the board's tmux, never one in yours or in Herdr; from a session, only those of the tasks it drives; the web board's Delete offers the same
- `hc pin <id>` pins a task to the top of the board, under those pinned before it, `hc unpin <id>` takes the pin off; `hc ls` marks its title with ▲, the web board tags it `pinned`, and its panel has a Pin to top button
- `hc master <id>` makes a task the master, the one you talk to by voice, `hc master` prints it, `hc master off` takes the mark off; the board and `hc ls` mark its title with ◆, see [Talk by voice](#talk-by-voice)
- `hc talk "<text>"` says something to the master and prints what it says back until its turn ends; `--no-wait` only sends, `--follow` prints all it says until you stop it
- `hc move <id> <state>` moves a session, the state as the board shows it, `Running` or `Needs me`, and `Parked` closes it
- `hc adopt <id>` moves a session from your tmux into the board's
- `hc limits` shows each limit and when it resets
- `hc review` lists the tasks in Review, see [Review queue](#review-queue)
- `hc open` opens the web board on `http://127.0.0.1:7337`; in WSL, or when no browser opens, it logs in the browser the daemon cannot tell runs as you, which is then paired as `browser` in `hc devices`
- URLs on the web board are links that open in a new tab
- `hc pair <name>` lets a phone reach the board, see [From your phone](#from-your-phone)
- `hc restart` restarts the daemon
- `hc update` installs the latest release, checked against its `SHA256SUMS`, then restarts the daemon; `-y` skips the question; `u` or `:update` does the same from the board
- a board left open reloads itself once the daemon runs a newer `hc`, and keeps its view: Done shown or not, the order, the filter, the open view, the cursor and the scroll
- `hc help` lists every command
- every `<id>` accepts a unique prefix

## Profile tabs

- with two profiles or more in `[profiles]`, the boards show a tab per profile: `All`, then each profile in the order of the config
- a tab shows the tasks of its profile, with every task above and below them, so a coordinator and the tasks it drives show together whatever their profiles
- on the terminal board, the tab line sits above the table, the current tab highlighted: `[` and `]` move to the previous and the next one
- the board keeps its tab in `tab` next to the board's database, and the next board opens on it
- on the web board, the tabs sit under the top bar and filter both Board and List; that browser keeps the tab picked
- the counts at the top follow the tab: what waits for you, and how many tasks it shows
- `hc ls -p <profile>`, or `--profile`, lists the tasks of one tab, and `GET /api/tasks?profile=<profile>` returns them

## What drives a task

- a task can carry a kind, what drives it, and a ref, the link to it
- `mr`: a merge or pull request; `todo`: a todo kept elsewhere; `guide`: guidance or an open question, with no set end; `lead`: a coordinator that drives other tasks
- `hc new --kind mr --ref https://github.com/acme/shop/pull/12 "<prompt>"` sets both on a new task
- `hc kind <id> todo https://example.com/todo/42` sets them on a task already there, `hc kind <id> none` clears the kind
- a task with no kind that drives others shows `lead`, and one whose ref is a merge or pull request shows `mr`
- the KIND column of the terminal board shows it, and the detail of a task its kind and its ref; the column shows by default once `tracked` names a profile, and `C` shows or hides it either way
- the web board puts a badge on each card, a link to the ref, a Kind column in the List, and a sort by kind
- `tracked = ["work"]` in the config names the profiles whose tasks should say what drives them: one that says nothing shows `untracked`, in red, until you set its kind
- `PATCH /api/tasks/<id>` takes `kind` and `ref`, and every task in the API carries `kind` and `ref` as set, and `shown_kind` as the boards show it; `hc ls --json` too

## Where sessions run

- sessions started from the board run in a tmux server of their own
- they never show up in your tmux
- they start without what belongs to the terminal hc was started from: no `TMUX`, `HERDR_*`, `DIRENV_*`, `CLAUDE_*` or terminal ids, and what direnv exported there is undone
- so a profile's `CLAUDE_CONFIG_DIR` or other Claude Code variables go in its `[profiles]` command or its `settings.json`, as they must for the service
- a session in tmux is driven through tmux, whatever `HERDR_*` variables that tmux was started with
- a session you start yourself is tracked too, and stays where you started it
- closing the board stops nothing
- a session killed or crashed is closed within a minute, as its end would have closed it: the daemon looks for its process in the pid files Claude Code keeps in the `sessions` folder of its config dir; one that a tmux or Herdr pane still holds, or that is less than a minute old, stays
- `private_tmux = false` opens the board's sessions as windows in your tmux instead
- a session you start in a [Herdr](https://herdr.dev) pane is tracked with that pane, and the board shows `herdr` where it runs
- a `/clear` or a compaction there is followed by its pane, as in tmux
- the web board marks each live session on its card, its list row and its panel: `hc` in the board's tmux, `tmux` in yours, `herdr` in a Herdr pane
- a pane moved to another workspace changes its id: the board finds it again by its session id, or, without Herdr's Claude Code integration, as the only agent in the session's directory that no other session holds
- with two such agents it cannot tell which one is the session: it takes no reply and is not resumed, answer it in Herdr
- `hc reply` sends to it with `herdr agent prompt`, `hc keys` with `herdr agent send-keys`
- the board never resumes a session Herdr still runs, parked or not: a second `claude` would answer in the same conversation
- `a`, `hc attach` and the phone enter it with `herdr agent attach`, and `Ctrl-]` comes back: it hangs that attach up, the agent runs on
- while you are in, the pane takes the size of your screen, and its own again once you leave
- the web board's Go to terminal brings its pane to the front in Herdr
- a dialog there takes its keys, not a reply: Herdr takes no prompt while one shows
- parking it, or its timer running out, leaves its Herdr pane open
- `hc reset` and a coordinator's news reach only a session in tmux
- once Herdr no longer runs it in a pane, or `herdr` is not installed, it counts as closed, and a reply resumes it in tmux

## Recent tasks

- the board notes when you enter a task: `a`, `hc attach`, the phone, or Go to terminal on the web board
- `tab` on the board opens the last 10 tasks you entered, the latest first, in a box over the board
- `tab`, `j` or the arrows move, `enter`, `a` or the number of the row, `1` to `9` then `0`, enters one, `esc` closes
- on the terminal board `Ctrl-\` opens the list in every view, over a session or a plugin in the frame too, which then no longer get the key; `esc` goes back to what was there, a line you were typing included, and a pick closes it
- inside a session of the board's tmux that has the whole terminal, `Ctrl-\` opens the same list in a box over the session, the cursor on the task you were in before; it needs tmux 3.2 or later
- `Ctrl-^`, `Ctrl-6` in most terminals, goes straight back to the task you were in before, without the list; pressed again, it comes back
- `Ctrl-Tab` does the same as `Ctrl-^`, in a terminal that tells it from `Tab`
- either leaves the session for that one, wherever it runs; `Ctrl-]` still comes back to where you came from
- `hc switch` opens the list from any terminal, and enters the task there
- a done task you hid is left out

## Schedules

- a schedule starts a task with the same prompt at a time of day: `08:00`, daily, weekdays, weekends or `mon,wed,fri`
- or on a cron line, minute hour day month weekday: `hc schedule add --cron '*/15 * * * *' -t Triage "sort new issues"`
- a cron run waits while the previous one still works or waits on you, then follows catch-up as below
- `S` on the board lists them; `n` there creates one, `space` pauses it, `r` runs it now
- `hc schedule add --at 08:00 --catch-up -t Standup "summarise yesterday's commits"` does the same from the shell
- each run is a normal task on the board, titled with the schedule and the day, and the time for a cron line
- the ↻ column of the board and of `hc ls` names the schedule of a run by its short id, `-` for a task started by hand, the review queue shows ↻ before its title, and the web board a `schedule` tag
- a schedule with a timer closes each run once its timer runs out, see [Timers](#timers)
- a new run moves the previous one to Done, unless you moved it, answered it, replied to it or it is still working
- with catch-up, a run the machine slept through starts once it wakes, however late, and only once
- without catch-up, a missed run is skipped until the next time
- the daemon runs schedules, so it must be running: `hc service install`

## Timers

- a timer closes a task once it runs out: `hc new --timer 10m "<prompt>"`, or `hc timer <id> 10m` on a task already there
- a timer counts from when you set it, takes a duration such as `90s`, `10m` or `1h30m`, up to a week, and `off` removes it
- the ⏱ column of the board and of `hc ls` shows the time left, `-` without a timer, the review queue ⏱ before the title, and the web board a tag
- once it runs out, within half a minute, the task moves to Done and its session ends, whatever it was doing
- a task you moved to Done yourself only loses its timer: a session you kept open there stays
- `X` on the board deletes a task in 10 minutes, as `x` does but without a question: the ⏱ column shows `✗` and the time left, unless the timer runs out first
- `X` again keeps the task, and so does a task that runs again: a reply or a start brings it back to Running
- a schedule gives each of its runs a timer: `hc schedule add --timer 10m ...`, or `hc schedule timer <schedule> 10m` on one already there
- the daemon runs timers, so it must be running

## Model and effort

- a task starts on the model and the effort level of its profile, unless you pick them
- `hc new --model sonnet --effort low "<prompt>"` picks both, each one on its own too
- the model is an alias such as `sonnet` or `haiku`, or a full model name
- the effort level is `low`, `medium`, `high`, `xhigh` or `max`
- every session of the task, a resume included, starts `claude` with `--model` and `--effort`
- a schedule picks them for each of its runs: `hc schedule add --model haiku --effort low ...`
- `hc schedule model <schedule> sonnet` or `hc schedule effort <schedule> low` changes one already there, `default` goes back to the profile's
- `hc show <id>` and `hc schedule ls` show both
- the MODEL column of the board and of `hc ls` shows the model short, such as `opus`: the one picked, or else the one the latest session answers with
- the EFFORT column shows the effort level: the one picked, or else the one the latest session reports, through the status line forwarder of [Limits and cost](#limits-and-cost)

## Review queue

- `R` on the board, or `hc review`, lists the tasks in Review, the one waiting longest first, with how long each has waited
- each row shows its repo, its branch and its change: the commits since the task started, the files and lines
- TESTS is the last test command the task ran, passed or failed; `test_pattern` says which commands run tests
- REVIEWER is the verdict of the task's last reviewer sub-agent: one that loaded `/reviewer`, or of a type such as `code-reviewer`
- DELIVERY is how the change ships, from what the task did, whatever the rule it followed
- a pull or merge request the task opened, or mentions on a branch, shows as `PR #12`, with its state when `gh` or `glab` is installed
- it must belong to the project of the task's git remote, or, without a remote, live on github.com or gitlab.com
- commits on the default branch show what is left to push, or `pushed`
- changes not committed yet show `uncommitted`; files git does not track do not count
- commits on another branch with no pull request show `no PR yet`
- `o` opens the pull request in the browser, or else the diff of the commits in git's pager
- `enter` shows the task on the board
- a task whose change has shipped moves to Done: the daemon looks every 45 seconds, queue open or not, whether the task's session has ended or not
- shipped is pushed to the default branch by the task, with nothing left to commit
- or merged, through a pull request the task opened or that holds its commits
- the daemon asks `gh` or `glab` about a pull request only while it is open, at most every 2 minutes
- the last line: how long a task waited in Review on average, and the average cost of a task Done, over 7 days

## Coordinators

- a task can drive other tasks: it briefs them with `hc new`, relays decisions with `hc reply`, and reads them with `hc show`
- `hc new --parent <task> "<prompt>"` puts the new task under the one that drives it; `--parent self` is the task of the session hc runs in
- `hc link <task> <parent>` puts a task already there under another one, `hc unlink <task>` takes it out
- from inside a session, `hc link` and `hc unlink` move only the session's own task or one it drives: the parent presses keys in the tasks under it
- a task has one parent at most, and a parent can be any task; a loop is refused
- deleting a task deletes the tasks under it at any depth, by `x`, `X`, `hc rm` or the web board; `x` and the web board say first how many go with it
- the board, `hc ls` and the web list draw the tree in the TASK column: a parent says how many tasks it drives, `▾ 2`, and each one hangs under it, after the parent's sub-agents, on a `├─` or `└─` branch
- each tree takes a color of its own, picked from the task at its top, on the board and on the web board
- a card of the web board names its parent with a `↳` tag, and a parent card says how many tasks it drives with a `▾` tag, in the color of their tree
- `self` works wherever a command takes a task, from inside a session: `hc show self`
- a parent hears from its children without polling: when a child stops in `Needs me`, `Review`, `Done` or `Parked`, the board types one line about it into the parent's session, after `[from hc]`
- the line says what the child asks, or its last words: `- 1a2b3c4d "Fix login" is in Review: pushed, PR #12 open`
- a child has to stay put 10 seconds first, so a permission prompt answered at once is no news
- a newer state replaces an older one not said yet, and a child back at work by then says nothing
- a move the parent made itself, such as `hc move <child> done`, is no news to it
- the board waits until the parent can hear: its turn is over, or it only waits on its own jobs, and its prompt is on screen
- it never types while the parent works, waits on you, shows a dialog, or has words in its prompt; a suggestion Claude Code draws there does not count
- it types into a parent once a minute at most, all its children's news in one message, and never opens a session for it
- `hc inbox [<task>]` lists what a task heard and what waits to be said, the calling task by default
- the history of a task names the task that moved it: `by task 1a2b3c4d`
- each task can keep a handoff file: where the work stands, written so that a fresh context, or the task driving it, can pick it up
- it lives next to the board's database, never in the checkout: `hc handoff path` prints where, and a session the board starts finds it in `HC_HANDOFF`
- `hc handoff init` writes a template, `hc handoff [<task>]` prints it, the calling task by default; the agent keeps it up to date with its own tools
- its sections, each optional: `## Status`, `## Running`, `## Waiting` with one `- on <who>: <what>` line each, `## Next`, and a `## Queue` of `- [ ]` and `- [x]` items
- `<who>` is `you`, a task id, or anything else such as `ci`; HTML comments are guidance and never count
- `hc show`, the detail and the web board sum it up: its status, what waits on whom, what is next, and the queue
- `hc reset <task>` clears a task's context between two turns, then points the fresh one at its handoff, on the same task; it refuses while the task works, and without a handoff that says something; from inside a session, it clears only the session's own task or one it drives
- `hc team [<task>]` is a coordinator's view: the tasks under it at any depth, their state, their queue, and where each stands, the calling task by default
- it lists first what waits on you among them: a question, a change in `Review`, or a `- on you:` line of a handoff, the coordinator's own included
- `w` on the board opens the same view for the task under the cursor, or for its parent when it drives none; the web board shows it in the detail of a task that drives others
- `hc reply` from inside a session puts its sender before the message: `[from task 1a2b3c4d] stop`, so the other session never takes it for your words
- `hc new` from inside a session does the same to the task's first prompt
- a schedule from inside a session does the same to each of its runs, and so does one whose prompt, directory, profile, model or effort another session changed; once you write its prompt yourself, its runs are yours again
- a slash command keeps its place and the label goes before its arguments
- a slash command runs as if you typed it, label or not: from inside a session, `hc reply` sends one only to the tasks that session drives, at any depth, and `/compact` to any
- `hc new` from inside a session takes a bare slash command only for a task it drives, and a command followed by words for any; a schedule it writes takes only the latter
- your own messages, sent from a board or from a shell outside any session, carry no label; what you say by voice carries `[voice]`, see [Talk by voice](#talk-by-voice)
- hc tells an agent from you by what Claude Code and the board put in a session's environment: `CLAUDE_CODE_SESSION_ID`, `CLAUDECODE` and `HC_TASK`
- the last line on the board, `hc show`, the detail and the web board name the sender of each labeled message: `coord`, `task`, `other` or `hc`
- `hc keys` cannot carry a label: the board records who pressed them, and from inside a session it works only on the tasks that session drives, at any depth
- the label keeps honest agents apart, not hostile ones: anything that runs as you can read the token and reach the daemon

## Talk by voice

- one task at a time is the master: the one you talk to by voice, from a phone or a desktop push-to-talk
- it drives the other tasks as a [coordinator](#coordinators) does; brief it in its prompt or profile to answer in a few spoken sentences, also when a task it drives has news, and to put the long version in a `<details>` block
- `hc master <task>` makes a task the master, `hc master` prints it, `hc master off` takes the mark off; `hc master self` from inside a session
- a session moves the mark only between itself and the tasks it drives: your words by voice go to the master, so it never takes the mark from, or off, a task it does not drive
- the mark follows the session: a `/clear` moves it to the new task, and `hc reset` keeps the task, so a client never needs a task id
- the board and `hc ls` mark its title with ◆, after the ▲ of a pin, and the web board tags it `master`
- `hc talk "<text>"` types `[voice] <text>` into the master's session and prints what it writes back once it reads your words, one block per line, until its turn ends
- it types while the master works too: Claude Code reads it at its next step, and what the master writes before that is not your answer
- it refuses when the master has no live session, or something covers its prompt: a panel such as `/status`, a menu, a dialog, or words waiting there; and stops when a dialog comes up before the turn ends
- it says `Not delivered` when the master did not take your words within 5 seconds, and exits 1
- only you talk by voice: `hc talk` from inside a session is refused, an agent sends the master a message with `hc reply`
- `--timeout` gives up waiting for the end of the turn, after 10 minutes by default; `--no-wait` only sends
- `hc talk --follow` prints everything the master says until you stop it, its news included, and `--json` one line per event: `{"event": "say", "id": "<cursor>", "data": {...}}`, `hc talk --json "<text>"` the same until the turn ends
- `[voice]` marks your own words: the log of the boards and `hc show` show them as yours, marked `voice`, never as another agent's
- what comes back is plain text to read aloud: no `<details>` block, code block, markdown, link or id
- so the master can put the long version for the screens in a `<details>` block: the boards still show it
- a client talks to the daemon over the API, on the computer or from a [paired device](#from-your-phone), like every other route
- `GET /api/master` answers `{"task": <task>}`, 404 without a master; `PUT /api/master` with `{"task": "<id>"}` sets it, `DELETE /api/master` takes it off
- `POST /api/talk` with `{"text": "..."}` types it and answers 202 once the master took it, within a second most of the time, with `{"task": "<id>", "talk": "<talk id>", "cursor": "<cursor>"}`; 404 without a master, 409 with a reason when it cannot type, 403 from a session, 504 when it did not take it within 5 seconds
- `GET /api/talk/events?cursor=<cursor>` streams Server-Sent Events after that cursor, from now on without one
- each event has an `id:`, a cursor: `Last-Event-ID` resumes after a drop with nothing missed or repeated
- event `say`, `{"text": "...", "turn_end": false, "at": <unix seconds>}`, for each text block the master writes, whatever started its turn: your voice, a typed reply, a task's news
- `turn_end` is true on the last `say` of a turn, or on an empty one when the turn ends without text
- event `heard`, `{"talk": "<talk id>", "text": "...", "at": <unix seconds>}`, once the master reads what you said, one per talk even when Claude Code reads several at once
- a client ignores `say` before the `heard` of its own talk, and ends on the first `turn_end` after it, as `hc talk` does
- event `state`, `{"state": "needs", "ask": "..."}`, when the master's state changes: `running`, `needs`, `review`, `done` or `parked`
- a `: ping` comment every 15 seconds
- the events live in the daemon's memory: once it restarts, a cursor from before gets every event since

## From your phone

- the daemon listens on `127.0.0.1` only: nothing outside the computer reaches it
- even on the computer, a request needs the daemon's token, a paired device, or to come from a program that runs as you
- the token lives in `~/.local/state/headcoach/token`, readable by you only, a new one each time the daemon starts, written again when it goes missing; `hc`, the hooks and the status line script send it
- the board's state, `~/.local/state/headcoach`, is readable by you only: its database, its log, the handoffs and the token
- another account on the computer, or a proxy that passes on the requests of other devices, as `tailscale serve` does, gets nothing without a pairing
- a tunnel or port forward you open yourself lets in, as you, whoever reaches its other end
- the daemon tells who runs a client on Linux and macOS; a browser it cannot place, such as a Windows one for hc in WSL, logs in once with `hc open`
- the token works from this computer only: through a proxy, a request needs a paired device, token or not, and `hc`, the hooks and the status line script send it to a daemon on this computer only
- [Tailscale Serve](https://tailscale.com/kb/1312/serve) puts it on HTTPS inside your tailnet: `tailscale serve --bg 7337`
- the daemon speaks plain HTTP: with a `host` that is neither loopback nor a tailnet address, it warns in its log that what a phone sends crosses that network as it is
- when the computer already serves HTTPS on 443, give Serve another port instead: `tailscale serve --bg --https=7443 7337`, and the board's address ends in `:7443`
- Serve routes add up: `tailscale serve --https=443 off` removes one already on 443
- a request from another machine needs a paired device, whatever Host it claims, and only a tailnet name (`*.ts.net`) or a loopback name is let in
- `hc pair phone` prints a code; open the board's tailnet address on the phone and type it within 10 minutes
- a code works once, and five wrong codes cancel it
- the phone keeps a token in a cookie; the daemon keeps only its hash
- on a phone the board is one list grouped by state, `Needs me` first, and a task opens full screen with the reply box and the keys for its question above the keyboard, or the card of an `AskUserQuestion` dialog
- the web board folds `Parked` and `Done` to their name and count, in its columns, its list and on a phone; a tap opens one, and that browser keeps it open
- `hc devices` lists the paired devices, `hc devices rm phone` unpairs one
- a device that does not reach the board for 90 days is unpaired on its own, and needs a new code
- hooks and pairing stay on the computer: a paired device cannot pair another
- a paired app can enter a session in the board's tmux, or in Herdr, the way `a` does on the terminal board: `GET /api/tasks/<id>/attach` runs `tmux attach`, or `herdr agent attach`, on the computer and streams it over a WebSocket
- leaving from the phone, or losing the connection, detaches: the session keeps running
- the phone and the computer can be in the same session at once, and the window takes the size of the screen used last
- a session you started in your own tmux can only be entered from the computer
- an app opens `wss://<board>/api/tasks/<id>/attach?cols=<n>&rows=<n>` with its device cookie
- binary frames carry the keys to tmux and the screen back; a text frame `{"type":"resize","cols":<n>,"rows":<n>}` resizes it
- byte `0x1d`, Ctrl-], leaves the session, and the socket closes with `Detached`; the `detach` key of the config does too
- byte `0x1c`, Ctrl-\, opens the switcher of [recent tasks](#recent-tasks) over the session: a pick moves the stream to that task, or ends it when the task runs in your own tmux
- both bytes keep their meaning whatever `[keys]` says, unless it gives `ctrl-]` or `ctrl-\` to another action of a session
- the stream carries no hint about Ctrl-], unlike `hc attach`: an app shows its own way out
- the daemon pings an attached app every 15 seconds: one that stops answering, or is unpaired with `hc devices rm`, is hung up
- on Android, Chrome's "Add to Home screen" installs the board as an app

## Limits and cost

- the top of the board draws each limit like Claude Code's `/status`: a thin meter, the share used and when it resets
- when the current pace hits a limit before it resets, it says when instead
- a narrow board keeps short meters in its left column
- profiles that share an account count as one, and each limit names its profiles when they differ
- Claude Code reports limits, cost, context size and effort level to the status line only
- add this line to your status line script, after it has read its input into `$input`:
- `printf '%s' "$input" | ~/.local/share/headcoach/hc-status.sh`
- cost is what the tokens would cost at API prices, also on a subscription
- limits per model are not reported and are not shown

## Configuration

- `hc config init` writes `~/.config/headcoach/config.toml`, with every key explained
- `hc hooks install -c ~/.claude-team -c ~/.claude-personal` covers several Claude Code profiles
- `[keys]` changes the keys of the board, see [Your own keys](#your-own-keys)
- one `[profiles]` line per profile tells the board how to launch it
- `theme` picks the colors of the terminal and web boards: `terminal` (follows your terminal, or the system's light or dark mode in the browser), `bright`, `nord` or `k9s`, or [one of your own](#your-own-theme)
- the Theme menu of the web board picks another one for that browser only, and `<theme> (config)` follows the config again
- `hc tui --theme k9s` tries a theme without touching the config
- `C` on the board saves its columns to `columns` next to the board's database, one name per line, a hidden one after a `-`
- `welcomed` next to the board's database says the board showed its welcome; delete it to see the welcome again
- `test_pattern` names the commands that run tests, for the review queue, by default `make check`, `go test`, `npm test`, `pytest` and the like; `""` turns it off
- `persona_pattern` names the skills that count as a persona, by default `(^|[-_])(developer|reviewer|architect|researcher|planner|tester)($|[-_])`
- `workdir = "~/code"` makes `hc new -C myidea` mean `~/code/myidea`
- `done_hide_after = "12h"` hides a task that has been in Done that long, as `h` does; `0` never does; a pinned task, or one you showed again with `h`, stays
- `tracked = ["work"]` shows `untracked` on the tasks of those profiles that do not say what drives them, see [What drives a task](#what-drives-a-task)
- `mouse = true` lets a click on a task id in an open session open that task, and a click on the board do what it lands on: a tab of the tab bar goes to it, a key the header shows, such as `<a>`, presses it, and `<ctrl-]>` under a frame acts as `Ctrl-]`; the board then takes the mouse, so Option-drag on macOS or Shift-drag elsewhere selects text
- `spotify = true` shows the track Spotify plays at the bottom right of the board, with an equalizer that moves while it plays: `<` goes to the previous track, `=` plays or pauses, `>` goes to the next; macOS asks once to let your terminal control Spotify, Linux needs `playerctl`; with `mouse = true`, the buttons `◀◀ ▮▮ ▶▶` at the end of the line take a click
- `embed = true` shows the session `a` enters inside the terminal board's frame, with the header and the bottom line still in sight, instead of handing it the whole terminal; the header shows the session's task, profile, user@host, repo, branch and folder in place of the board's keys, Claude Code's status line moves to the frame's top border and its mode line to the bottom one, so the frame ends on the input box; `Ctrl-]` comes back; with `mouse = true`, a click inside the frame goes to the session, the rest to the board; a session of neither tmux nor Herdr still takes the whole terminal
- a `[[plugins]]` entry, a `name` and a `command` such as `name = "Watch"` and `command = "mytool"`, adds a tab to the terminal board, after the profiles; on it the command runs and draws live inside the board's frame, in one of two modes: watched, the board has the keys, `[` and `]` switch tabs; `a` or `enter`, or a click in the frame with `mouse = true`, enters it, every key then goes to the command, and `Ctrl-]` gives the keys back to the board; the command starts at the first visit of its tab, runs on when the tab is left, starts again when it has left by itself, and ends with the board; `embed` is not needed; an optional `status` command, such as `status = "mytool status"`, runs at the start, every 30 seconds and when the tab is left, and its first line shows on the tab after the name, `?` when it fails; keep the token of a service out of the config file, and have these commands read it from the environment or a keychain
- `enter = true` in a `[[plugins]]` entry enters the plugin as soon as `[`, `]` or a click lands on its tab: the keys are the command's at once, with no `a`; the cost is that `[` and `]` no longer walk past that tab, so press `Ctrl-]` first to give the keys back to the board, and `a` enters again
- `key = "f2"` in a `[[plugins]]` entry gives the plugin a key of its own, `f1` to `f12`, or `ctrl-` and a letter other than `c`, `q`, `h`, `i`, `j` and `m`, each plugin its own; in every view of the board it goes to the plugin and enters it, and pressed there again it goes back to where you were: the session, the other plugin, the table, the detail of a task, or the line you were typing, with its text; a box that waits for a key, such as the help or a question, is closed first; the tab and the line under a frame show it, and with `mouse = true` a click on that line presses it; leave the plugin another way, such as by a click on a tab, and the line or select mode you came from is closed; in a session that has the whole terminal the board sees no key, so it does nothing there; a `ctrl-` key is taken away from the session in the frame and from another plugin, which no longer get it
- `graphics = true` in a `[[plugins]]` entry passes the images its command draws with the [kitty graphics protocol](https://sw.kovidgoyal.net/kitty/graphics-protocol/) on to your terminal, which has to speak it and draw its Unicode placeholders, as kitty does; in tmux it needs `set -g allow-passthrough on`, which passes a picture on only while the board's pane is in sight, or `all`, which always does; the command finds `HC_GRAPHICS=kitty` in its environment; only graphics sequences with `q=2`, each piece of an image included, and the data in the sequence itself (no `t`, or `t=d`) pass, and one that shows a picture, `a=T` or `a=p`, only with `U=1`, so a command draws with placeholder cells; the plugins with the key share the terminal's image ids
- a `--dir` folder that does not exist yet is created after a y/n prompt

### Your own theme

- a theme is a file, `themes/<name>.toml` next to `config.toml`: this one, `~/.config/headcoach/themes/dusk.toml`, is the theme `dusk`

```toml
extends = "nord"          # start from a built-in theme, and change only some colors

text        = "#E0DEF4"
muted       = "#908CAA"
heading     = "#F6C177"
accent      = "#C4A7E7"
alarm       = "#EB6F92"
warm        = "#F6C177"
running     = "#9CCFD8"
needs       = "#F6C177"
review      = "#EBBCBA"
done        = "#7FB28A"
parked      = "#31A2B8"
selected    = "#403D52"
cursor_text = ""
teams       = ["#C4A7E7", "#9CCFD8", "#F6C177", "#EBBCBA"]
```

- `theme = "dusk"` in the config, `HC_THEME=dusk` or `hc tui --theme dusk` picks it, like a built-in theme
- `mkdir -p ~/.config/headcoach/themes && hc theme dump nord > ~/.config/headcoach/themes/mine.toml` writes a theme with all its colors, to start from
- every key is optional: a color left out is the one of the theme it `extends`, `terminal` when it extends none
- a color is `"#RRGGBB"`, or a number: 0 to 15 for your terminal's own colors, 16 to 255 for the 256-color ones

| Key | What it colors |
| --- | --- |
| `text` | the text; `""` is your terminal's own color |
| `muted` | what matters less: hints, tasks in Backlog and Done; `""` is faint text |
| `heading` | the headings of the tables; `""` follows `text` |
| `accent` | the labels and the logo of the header, the border of the input box, links, your own words in a session's log |
| `alarm` | errors, failed tests, a usage limit or a context window almost full |
| `warm` | a usage limit or a context window filling up |
| `running` | tasks in Running, the keys the header shows, the borders of the tables |
| `needs` | tasks in Needs me, a message from another agent |
| `review` | tasks in Review |
| `done` | what went well: a task that just finished, passed tests, a limit with room left, Claude's words in a log |
| `parked` | tasks in Parked, the title of a table |
| `selected` | the bar under the cursor |
| `cursor_text` | the text on that bar, for a light one; `""` keeps the colors of the row |
| `teams` | the trees of tasks that drive others, each tree one color of the list; `[]` gives them all `accent` |

- the Theme menu of the web board lists your themes too: it has no cursor bar, takes its background from the theme yours `extends`, or a light or dark one that suits your `text` without one, and shows xterm's shades for 0 to 15
- reload the page after a change of the file
- a mistake in the file of the theme you pick stops the terminal board at the start, with the file, the key and what is wrong; the daemon writes it in its log and leaves that theme out of the menu
- a file cannot have the name of a built-in theme

## Uninstall

- `hc service uninstall`
- `hc hooks uninstall`
- delete the `hc` binary: `~/.local/bin/hc`, or the one in your Go bin directory
- delete `~/.local/state/headcoach` and `~/.local/share/headcoach` to drop the board data

## Develop

- `make check` runs gofmt, go vet and the tests
- `make build` builds `./hc`
- `./hc serve -v` runs the daemon in the foreground and logs every request
- `scripts/demo.sh` fills a throwaway board with example sessions
- `vhs scripts/demo.tape` records `docs/demo.gif` from that board, its head says how to set one up
- `make dist` cross-compiles for macOS and Linux into `dist/`
- `hc restart` restarts the service after `make install`

## Layout

- `cmd/hc`: the entry point
- `internal/board`: the state machine, hook events in and task state out
- `internal/store`: the SQLite storage
- `internal/review`: what the review queue reads from transcripts, git and the forge
- `internal/schedule`: when a schedule runs next
- `internal/handoff`: what the board reads from a task's handoff file
- `internal/usage` and `internal/limits`: tokens, cost and the usage limits
- `internal/api` and `internal/client`: the JSON shapes of the API, and its client
- `internal/server`: the daemon, its JSON API and the web board
- `internal/cli`: the commands
- `internal/tui`: the terminal board
- `internal/keys`: the actions of the board and the keys that do them
- `internal/theme`: the color themes, built-in and from files
- `internal/install`: the hooks in `settings.json` and the login service
- `internal/tmux`: everything that touches tmux
- `internal/herdr`: everything that touches Herdr

## License

- Apache-2.0, see `LICENSE`
- bugs and ideas are welcome as issues, see `CONTRIBUTING.md`
