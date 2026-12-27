#!/bin/sh
# Two runs of this image writing into the same /out tree corrupt each other, so
# every entry into the container serializes on one lock file. The default lives
# in the data volume, which a manual run and an orchestrator tick both mount, so
# a tick waits for the human instead of rendering over them.
#
# LINKDING_SSG_LOCK_FILE: lock path; empty disables locking (e.g. read-only /data)
# LINKDING_SSG_LOCK_TIMEOUT: seconds to wait for the lock before giving up
set -eu

lock_file="${LINKDING_SSG_LOCK_FILE-/data/.linkding-ssg.lock}"
lock_wait="${LINKDING_SSG_LOCK_TIMEOUT:-1800}"

# BusyBox flock has no -w (only -n, or wait forever), so the bound comes from
# timeout, which interrupts the blocking flock(2) with SIGTERM.
if [ -n "$lock_file" ]; then
    exec 9>"$lock_file"
    if ! timeout "$lock_wait" flock 9; then
        echo "error: another linkding-ssg run holds $lock_file (waited ${lock_wait}s)" >&2
        exit 75
    fi
fi

exec /usr/local/bin/linkding-ssg "$@"
