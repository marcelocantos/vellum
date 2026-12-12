#!/bin/sh
# Snapshot the user's served-folder list, run a command, and fail when
# the file changed, even if a writer replaced it with identical bytes.
# The list is roots.json under the viewer cache
# (os.UserCacheDir()/vellum/view): ~/Library/Caches on macOS, %LocalAppData%
# on Windows, $XDG_CACHE_HOME or ~/.cache elsewhere.
#
# Prints the sha256 before and after, then "changed" or "unchanged".
# Never prints a path. A change exits 1. An unchanged list exits with
# the command's status.
set -eu
if [ "$#" -eq 0 ]; then
	echo "usage: served-folder-list-check.sh command [args...]" >&2
	exit 2
fi

snapshot_list() {
	python3 -c '
import hashlib, os, sys
from pathlib import Path

def snapshot():
    if sys.platform == "darwin":
        base = Path(os.environ["HOME"]) / "Library" / "Caches"
    elif sys.platform == "win32":
        base = Path(os.environ["LOCALAPPDATA"])
    else:
        xdg = os.environ.get("XDG_CACHE_HOME")
        base = Path(xdg) if xdg else Path(os.environ["HOME"]) / ".cache"
        if xdg and not base.is_absolute():
            raise ValueError("relative cache directory")
    try:
        with (base / "vellum" / "view" / "roots.json").open("rb") as f:
            digest = hashlib.sha256(f.read()).hexdigest()
            st = os.fstat(f.fileno())
    except FileNotFoundError:
        return hashlib.sha256(b"").hexdigest() + " missing"
    # The viewer commits grants by renaming a temporary file over the list.
    # Timestamps also detect in-place writes. Reading changes only atime.
    return f"{digest} {st.st_dev} {st.st_ino} {st.st_mtime_ns} {st.st_ctime_ns}"

try:
    print(snapshot())
except (OSError, KeyError, ValueError):
    sys.exit("could not snapshot the served-folder list")
'
}

before=$(snapshot_list)
set +e
"$@"
status=$?
set -e
after=$(snapshot_list)
echo "before ${before%% *}"
echo "after  ${after%% *}"
if [ "$before" != "$after" ]; then
	echo "changed"
	exit 1
fi
echo "unchanged"
exit "$status"
