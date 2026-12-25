#!/bin/sh
# Run one gate command with a time limit, and say which command it was if
# the limit is reached. The cvfile's $runner, so every gate command has it.
#
#   scripts/with-limit.sh 15m <command> [args...]
#
# This is the backstop. A converter that cannot start is caught first, by
# name and in seconds, by the gate's deps-present.
set -u
limit="$1"
shift
# coreutils installs it as gtimeout on macOS unless its gnubin is on PATH.
timeout=$(command -v timeout || command -v gtimeout) || {
	echo "with-limit: no \`timeout\` or \`gtimeout\` on PATH (brew install coreutils)" >&2
	exit 1
}
"$timeout" --kill-after=10s "$limit" "$@"
rc=$?
if [ "$rc" -eq 124 ]; then
	echo "with-limit: stopped after $limit without finishing: $*" >&2
elif [ "$rc" -eq 137 ]; then
	echo "with-limit: killed (at the $limit limit, or by something else): $*" >&2
fi
exit "$rc"
