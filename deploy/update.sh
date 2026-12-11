#!/bin/sh
# Pull, test, build and restart, on the Pi. Stops before touching the running
# server if any step fails.
# The braces make sh read the whole script first, so a git pull that changes
# this file cannot confuse the run in progress.
{
set -e
cd "$(dirname "$0")/.."
PATH="$PATH:/usr/local/go/bin"
git pull --ff-only
(cd app && go test ./... && go build -o ../desk-display.new .)
mv desk-display.new desk-display
./deploy/start.sh
echo "desk-display restarted: $(git log --oneline -1)"
exit
}
