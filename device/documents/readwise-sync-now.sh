#!/bin/sh
# Name: Readwise: sync now
# Author: kindle-readwise
#
# Sends what's waiting now and shows the result on the screen (also in status.txt).

REL=/mnt/us/extensions/kindle-readwise
BIN=/var/local/kindle-readwise/kindle-readwise
if [ ! -x "$BIN" ]; then
	cp "$REL/kindle-readwise" /tmp/krw && chmod 755 /tmp/krw && BIN=/tmp/krw
fi
eips 1 2 "Readwise: syncing..." >/dev/null 2>&1
"$BIN" sync --show > "$REL/sync-now.txt" 2>&1
