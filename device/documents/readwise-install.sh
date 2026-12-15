#!/bin/sh
# Name: Readwise: install
# Author: kindle-readwise
#
# Copies the program to the Kindle's own storage and adds the startup job that runs it in the
# background. Run it again after copying a new version. Notes go to install.txt.

REL=/mnt/us/extensions/kindle-readwise
DEST=/var/local/kindle-readwise
JOB=/etc/upstart/kindle-readwise.conf
LOG=$REL/install.txt
ROW=2

say() {
	echo "$*" >> "$LOG"
	eips 1 "$ROW" "$*" >/dev/null 2>&1
	ROW=$((ROW + 1))
}
stop_here() {
	say "$1"
	say "Nothing was changed. Details: install.txt"
	exit 1
}

: > "$LOG"
date >> "$LOG"

# Check the program runs on this Kindle before touching anything.
cp "$REL/kindle-readwise" /tmp/krw-check 2>> "$LOG" && chmod 755 /tmp/krw-check \
	&& /tmp/krw-check version >> "$LOG" 2>&1 \
	|| stop_here "Install stopped: the program doesn't run here."
rm -f /tmp/krw-check
[ -f "$REL/kindle-readwise.conf" ] || stop_here "Install stopped: kindle-readwise.conf is missing."

mkdir -p "$DEST" || stop_here "Install stopped: can't make $DEST."
cp "$REL/kindle-readwise" "$DEST/kindle-readwise.new" 2>> "$LOG" \
	&& chmod 755 "$DEST/kindle-readwise.new" \
	&& "$DEST/kindle-readwise.new" version >> "$LOG" 2>&1 \
	|| { rm -f "$DEST/kindle-readwise.new"; stop_here "Install stopped: the program doesn't run from $DEST."; }

stop kindle-readwise >> "$LOG" 2>&1
mv "$DEST/kindle-readwise.new" "$DEST/kindle-readwise"

mntroot rw >> "$LOG" 2>&1
cp "$REL/kindle-readwise.conf" "$JOB.new" 2>> "$LOG" && mv "$JOB.new" "$JOB"
copied=$?
mntroot ro >> "$LOG" 2>&1
[ "$copied" -eq 0 ] || stop_here "Install stopped: can't write the startup job."

initctl reload-configuration >> "$LOG" 2>&1
start kindle-readwise >> "$LOG" 2>&1
sleep 2
status kindle-readwise >> "$LOG" 2>&1

if status kindle-readwise 2>/dev/null | grep -q running; then
	say "Readwise is installed and running."
	[ -f "$REL/config.txt" ] || say "Add config.txt with your token to start sending."
else
	say "Installed, but it isn't running. Details: install.txt"
fi
