#!/bin/sh
# Start vellum serve-view for launchd. Prefers a repo-root ./vellum build,
# then the Homebrew install, then whatever is on PATH.
set -e

ROOT="$(CDPATH='' cd "$(dirname "$0")/.." && pwd)"

# launchd starts programs with a stripped environment. Match the Homebrew
# vellum wrapper PATH so mmdc, node, katex, prince, … resolve.
if [ -z "${HOME:-}" ]; then
  HOME="$(eval echo ~"$(id -un)")"
  export HOME
fi
export USER="${USER:-$(id -un)}"
export PATH="/opt/homebrew/bin:/opt/homebrew/sbin:/usr/local/bin:${HOME}/.cargo/bin:${HOME}/.local/bin:${HOME}/.py/bin:${HOME}/go/bin:/usr/bin:/bin:/usr/sbin:/sbin"

# The T3 Code listener defaults to the view port plus one, which bullseye
# holds on this machine (127.0.0.1:18743).
export VELLUM_T3_ADDR="${VELLUM_T3_ADDR:-127.0.0.1:18747}"

if [ -x "$ROOT/vellum" ]; then
  # Sign before exec so a rebuild keeps the designated requirement
  # (🎯T86). scripts/sign-dev-binary.sh logs and returns non-zero when
  # the identity is missing, signing fails, or codesign does not finish
  # before its timeout. The viewer still starts.
  "$ROOT/scripts/sign-dev-binary.sh" "$ROOT/vellum" || true
  exec "$ROOT/vellum" serve-view
fi
if [ -x "/opt/homebrew/opt/vellum/bin/vellum" ]; then
  exec /opt/homebrew/opt/vellum/bin/vellum serve-view
fi
exec vellum serve-view
