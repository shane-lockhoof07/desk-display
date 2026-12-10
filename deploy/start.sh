#!/bin/sh
# (Re)start the desk display in tmux. Settings, including API tokens, live in
# desk.env next to this script (readable only by you).
cd "$(dirname "$0")"
tmux kill-session -t desk-display 2>/dev/null
tmux new-session -d -s desk-display 'set -a; [ -f ./desk.env ] && . ./desk.env; set +a; ./desk-display 2>&1 | tee -a desk-display.log'
