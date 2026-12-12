#!/bin/sh
# Sign a checkout binary in place so a rebuild keeps the macOS privacy grant
# (🎯T86).
#
# TCC stores the code-signing designated requirement with the grant. A
# Go linker signs darwin/arm64 binaries ad hoc: `codesign -d -r-` prints
# `designated => cdhash H"…"`, and that hash changes whenever the bytes do.
# The identifier is "a.out" and is not part of the requirement, and signing
# ad hoc under a stable identifier still leaves the cdhash as the whole
# requirement. The same path was prompted on four rebuilds (24–25 Nov 2026),
# so the path is not a sufficient key.
#
# A Developer ID Application signature produces a requirement on the dev
# identifier and the signing team. The binary is signed in place.
#
# Usage: sign-dev-binary.sh <binary>
# VELLUM_DEV_SIGN_IDENTITY is the full name of an existing Developer ID
# Application identity. Configure it only where codesign is authorized
# to use its key.
#
# codesign --sign blocks while a keychain access dialog is open. A
# LaunchAgent has no terminal, so this script waits a short time and then
# leaves the binary as the linker built it (ad hoc, or unsigned on Intel).
# It signs a copy and replaces the original only after codesign exits, so
# a killed attempt cannot leave a half-signed binary. It does not change
# keychain ACLs or partition lists, and it does not create identities.
#
# A person at a terminal gets a longer wait to answer a dialog. Configured
# signing requires GNU timeout (gtimeout from Homebrew coreutils).
# VELLUM_DEV_SIGN_TIMEOUT overrides the positive wait in seconds per command.
# VELLUM_CODESIGN and VELLUM_SECURITY override the tool paths (tests).
# Exit 0 when signed, 77 when the identity is unavailable, 1 on other errors.
set -eu

bin=${1:?usage: sign-dev-binary.sh <binary>}
ROOT="$(CDPATH='' cd "$(dirname "$0")/.." && pwd)"

identity=${VELLUM_DEV_SIGN_IDENTITY:-}
case "$identity" in
	"Developer ID Application: "*) ;;
	"")
		echo "run-view: VELLUM_DEV_SIGN_IDENTITY is unset; running $bin as built" >&2
		exit 77
		;;
	*)
		echo "run-view: VELLUM_DEV_SIGN_IDENTITY must name a Developer ID Application identity; running $bin as built" >&2
		exit 1
		;;
esac

if ! timeout_bin=$(command -v gtimeout); then
	echo "run-view: gtimeout (Homebrew coreutils) is required for dev signing; running $bin as built" >&2
	exit 1
fi

# shellcheck source=release-signing.sh
. "$ROOT/scripts/release-signing.sh"
DEV_IDENTIFIER="$SIGN_IDENTIFIER.dev"

codesign_bin=${VELLUM_CODESIGN:-/usr/bin/codesign}
security_bin=${VELLUM_SECURITY:-/usr/bin/security}

# No terminal: launchd, ssh without a tty, go test. A dialog there has
# nobody to click it, and it must not hold the viewer.
if [ -t 0 ] || [ -t 2 ]; then
	default_timeout=120
else
	default_timeout=15
fi
sign_timeout=${VELLUM_DEV_SIGN_TIMEOUT:-$default_timeout}
case "$sign_timeout" in
	*[!0-9]*) sign_timeout=$default_timeout ;;
esac
if [ "$sign_timeout" -eq 0 ] 2>/dev/null; then
	sign_timeout=$default_timeout
fi

# GNU timeout starts a process group. Use KILL at the deadline so a signer
# that exits on TERM cannot leave a child that ignores TERM running.
run_bounded() {
	status=0
	"$timeout_bin" --signal=KILL "${sign_timeout}s" "$@" 2>&1 || status=$?
	if [ "$status" -eq 137 ]; then
		return 124
	fi
	return "$status"
}

one_line() {
	printf '%s' "$1" | tr '\n' ' '
}

keychain_wait() {
	echo "run-view: $1 did not finish within ${sign_timeout}s; keychain access may be waiting, so running $bin as built" >&2
	exit 1
}

sig=$(run_bounded "$codesign_bin" --display --verbose=2 "$bin") && sig_status=0 || sig_status=$?
if [ "$sig_status" -eq 124 ]; then
	keychain_wait "reading the signature of $bin"
fi
if printf '%s\n' "$sig" | grep -Fxq "Authority=$identity"; then
	verify_req="=identifier \"$DEV_IDENTIFIER\" and anchor apple generic and certificate leaf[field.1.2.840.113635.100.6.1.13] exists"
	run_bounded "$codesign_bin" --verify --strict -R "$verify_req" "$bin" >/dev/null && verify_status=0 || verify_status=$?
	if [ "$verify_status" -eq 0 ]; then
		exit 0
	fi
	if [ "$verify_status" -eq 124 ]; then
		keychain_wait "checking the signature of $bin"
	fi
fi

identities=$(run_bounded "$security_bin" find-identity -v -p codesigning) && id_status=0 || id_status=$?
if [ "$id_status" -eq 124 ]; then
	keychain_wait "listing signing identities"
fi
if [ "$id_status" -ne 0 ]; then
	echo "run-view: could not list signing identities; running $bin as built: $(one_line "$identities")" >&2
	exit 1
fi
if ! printf '%s\n' "$identities" | awk '
	sub(/^[[:space:]]*[0-9]+\)[[:space:]]+[[:xdigit:]]+[[:space:]]+/, "") &&
		$0 == "\"" ENVIRON["VELLUM_DEV_SIGN_IDENTITY"] "\"" { found = 1 }
	END { exit !found }
'; then
	echo "run-view: configured signing identity is unavailable; running $bin as built" >&2
	exit 77
fi

tmp=$(mktemp "${bin}.signing.XXXXXX")
trap 'rm -f "$tmp"' EXIT
cp -p "$bin" "$tmp"
sign_out=$(run_bounded "$codesign_bin" --force --timestamp=none --sign "$identity" \
	--identifier "$DEV_IDENTIFIER" "$tmp") && sign_status=0 || sign_status=$?
if [ "$sign_status" -eq 0 ]; then
	# The copy is beside the destination, so mv replaces it with one rename.
	mv -f "$tmp" "$bin"
	trap - EXIT
	echo "run-view: signed $bin as $DEV_IDENTIFIER"
	exit 0
fi
if [ "$sign_status" -eq 124 ]; then
	keychain_wait "signing $bin"
fi
echo "run-view: could not sign $bin as $DEV_IDENTIFIER; running as built, so macOS may ask for its privacy permissions again after each rebuild: $(one_line "$sign_out")" >&2
exit 1
