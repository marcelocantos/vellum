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
command -v timeout >/dev/null || {
	echo "with-limit: no \`timeout\` on PATH (brew install coreutils)" >&2
	exit 1
}
timeout --kill-after=10s "$limit" "$@"
rc=$?
if [ "$rc" -eq 124 ] || [ "$rc" -eq 137 ]; then
	echo "with-limit: stopped after $limit without finishing: $*" >&2
fi
exit "$rc"
