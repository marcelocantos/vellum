#!/bin/sh
# Start the Homebrew-installed vellum for the release LaunchAgent
# (com.marcelocantos.vellum-view-release). Arguments pass through to vellum.
#
# macOS keys a privacy grant to a program's real path, and Homebrew's contains the
# version (Cellar/vellum/<version>/...), so every upgrade asked again, and an
# unanswered dialog blocks /Volumes/Storage. Where the owner's daemon-pin tool exists,
# run the same release from its fixed, signed copy. Elsewhere the Homebrew binary
# runs as before.
#
# The program is bin/vellum-bin, not bin/vellum: the keg's bin/vellum is a wrapper
# that execs the hardcoded /opt/homebrew/opt/vellum/bin/vellum-bin, which would
# defeat the pin. The PATH that wrapper sets is set here instead.
#
# VELLUM_BIN overrides the program (no pinning).
set -eu

if [ -z "${HOME:-}" ]; then
  HOME="$(eval echo ~"$(id -un)")"
  export HOME
fi
export USER="${USER:-$(id -un)}"
export PATH="/opt/homebrew/bin:/opt/homebrew/sbin:/usr/local/bin:${HOME}/.cargo/bin:${HOME}/.local/bin:${HOME}/.py/bin:${HOME}/go/bin:${PATH:-/usr/bin:/bin:/usr/sbin:/sbin}"

if [ -n "${VELLUM_BIN:-}" ]; then
  BIN="$VELLUM_BIN"
else
  BIN="/opt/homebrew/opt/vellum/bin/vellum-bin"
  if command -v daemon-pin >/dev/null 2>&1; then
    # The agent's HOME is a private one (see install.sh); the pinned copy lives under
    # the account's real home, where daemon-pin finds it for every caller.
    ACCOUNT_HOME="$(eval echo ~"$(id -un)")"
    BIN="$(HOME="$ACCOUNT_HOME" daemon-pin path vellum bin/vellum-bin com.marcelocantos.vellum)"
  fi
fi
if [ ! -x "$BIN" ]; then
  echo "run-view-release: $BIN is not executable; install marcelocantos/tap/vellum" >&2
  exit 1
fi

if [ "${1:-}" = "--print-bin" ]; then
  printf '%s\n' "$BIN"
  exit 0
fi

echo "run-view-release: running $BIN $*" >&2
exec "$BIN" "$@"
