#!/bin/sh
# Name: Readwise: dry run
# Author: kindle-readwise
#
# Shows what would be sent, sends nothing and changes nothing. The list goes to dry-run.txt
# next to config.txt.

REL=/mnt/us/extensions/kindle-readwise
cp "$REL/kindle-readwise" /tmp/krw && chmod 755 /tmp/krw || {
	eips 1 2 "Readwise: the program isn't in extensions/kindle-readwise." >/dev/null 2>&1
	exit 1
}
eips 1 2 "Readwise: dry run..." >/dev/null 2>&1
/tmp/krw dry-run > /dev/null 2> "$REL/dry-run-errors.txt"
if [ -s "$REL/dry-run-errors.txt" ]; then
	eips 1 3 "Problem: see dry-run-errors.txt" >/dev/null 2>&1
else
	rm -f "$REL/dry-run-errors.txt"
	eips 1 3 "$(head -1 "$REL/dry-run.txt")" >/dev/null 2>&1
	eips 1 4 "The list is in dry-run.txt" >/dev/null 2>&1
fi
