#!/bin/sh
# Forward one Claude Code hook payload (stdin) to the headcoach daemon.
# Fire-and-forget: it never blocks or fails the session, even when the daemon is down.
# HC_IGNORE marks a helper run of Claude Code that must not show up as a task.
[ -n "${HC_IGNORE:-}" ] && exit 0
# The daemon's token file holds the header that proves the event comes from you: curl reads it from
# there, so it never shows on a command line. Without it, the daemon still knows a hook that runs as you.
token="${HC_STATE_DIR:-${XDG_STATE_HOME:-$HOME/.local/state}/headcoach}/token"
[ -r "$token" ] || token=/dev/null
url="${HC_URL:-http://127.0.0.1:7337}"
# The token goes only to a daemon on this computer, as hc sends it: HC_URL may name another host.
case "$url" in
  *@*) token=/dev/null ;;
  http://127.0.0.1 | http://127.0.0.1[:/]* | http://localhost | http://localhost[:/]* | http://\[::1\] | http://\[::1\][:/]*) ;;
  *) token=/dev/null ;;
esac
curl -s -m 2 -o /dev/null -X POST \
  -H @"$token" \
  -H 'Content-Type: application/json' \
  -H "X-Tmux-Pane: ${TMUX_PANE:-}" \
  -H "X-Tmux-Socket: ${TMUX%%,*}" \
  -H "X-Herdr-Pane: ${HERDR_PANE_ID:-}" \
  -H "X-Herdr-Socket: ${HERDR_SOCKET_PATH:-}" \
  -H "X-Config-Dir: ${CLAUDE_CONFIG_DIR:-}" \
  -H "X-HC-Task: ${HC_TASK:-}" \
  --data-binary @- "$url/api/hook" 2>/dev/null
exit 0
