#!/bin/sh
# Name: Readwise log check
# Author: kindle-readwise

# Tap this in the Kindle library after reading a few pages. It copies what the
# Kindle recorded about your reading into the readwise-check folder at the top
# of the Kindle's storage, so it can be read on the Mac over USB. It only reads
# system files and writes nothing outside that folder.
#
# To try it on a computer, point KCHECK_ROOT at a fake Kindle file tree.

R="${KCHECK_ROOT:-}"
STAMP=$(date '+%Y%m%d-%H%M%S')
OUT="$R/mnt/us/readwise-check/$STAMP"
REPORT="$OUT/report.txt"

mkdir -p "$OUT/logs" "$OUT/metrics" "$OUT/db" "$OUT/tz" || exit 1

say() {
    echo "$*" >> "$REPORT"
}

# copy_file copies $1 into the folder $2 if it exists and notes it.
copy_file() {
    if [ -f "$1" ]; then
        cp "$1" "$2/" 2>> "$REPORT" && say "copied  $1 ($(($(wc -c < "$1"))) bytes)"
    else
        say "missing $1"
    fi
}

say "Readwise log check"
say "local time: $(date '+%Y-%m-%d %H:%M:%S %Z')"
say "UTC time:   $(date -u '+%Y-%m-%d %H:%M:%S')"
say "uptime:     $(cat /proc/uptime 2>/dev/null)"
for f in "$R/etc/prettyversion.txt" "$R/etc/version.txt"; do
    [ -f "$f" ] && say "version:    $(head -n 1 "$f")"
done
say ""

# The live system log and the rotated ones. Page turns, book opens and closes,
# and sleep and wake events are written here.
copy_file "$R/var/log/messages" "$OUT/logs"
if [ -d "$R/var/local/log" ]; then
    for f in "$R"/var/local/log/*; do
        [ -f "$f" ] && copy_file "$f" "$OUT/logs"
    done
else
    say "missing $R/var/local/log/"
fi

# Reading metrics, on firmware that writes them to their own files.
found_metrics=no
for f in "$R"/var/log/metrics_* "$R"/var/log/cvm*; do
    if [ -f "$f" ]; then
        copy_file "$f" "$OUT/metrics"
        found_metrics=yes
    fi
done
[ "$found_metrics" = no ] && say "missing $R/var/log/metrics_* and cvm*"

# The book catalog: titles, ASINs and the percent read. Its path differs
# between firmware versions. sqlite3 makes a clean copy while the Kindle uses
# it; without it a plain copy has to do.
for db in "$R/var/local/cc.db" "$R/var/local/metadata/cc.db" \
          "$R/var/base-local/metadata/cc.db"; do
    [ -f "$db" ] || continue
    name=$(echo "$db" | sed "s|^$R||; s|^/||; s|/|_|g")
    if command -v sqlite3 >/dev/null 2>&1 &&
       sqlite3 "$db" ".backup '$OUT/db/$name'" 2>> "$REPORT"; then
        say "backed up $db"
    else
        cp "$db" "$OUT/db/$name" 2>> "$REPORT" && say "copied  $db"
        for extra in "$db-wal" "$db-shm" "$db-journal"; do
            [ -f "$extra" ] && cp "$extra" "$OUT/db/$name${extra#$db}"
        done
    fi
done
[ -n "$(ls "$OUT/db" 2>/dev/null)" ] || say "missing cc.db in all three places"

# The Kindle's own per-book reading time, in seconds.
copy_file "$R/mnt/us/system/freetime/freetime.db" "$OUT/db"

# The time zone, to line up log times with real times.
copy_file "$R/etc/localtime" "$OUT/tz"
for f in "$R/var/local/system/tz" "$R/var/local/system/tzVar" \
         "$R/var/base-local/metadata/system/tz" \
         "$R/var/base-local/metadata/system/tzVar"; do
    [ -f "$f" ] && copy_file "$f" "$OUT/tz"
done

say ""
say "done: $(date '+%Y-%m-%d %H:%M:%S %Z')"

# Show that it finished. The library redraws over this on the next tap.
command -v eips >/dev/null 2>&1 &&
    eips 1 1 "Readwise check done. Plug the Kindle into the Mac." >/dev/null 2>&1
exit 0
