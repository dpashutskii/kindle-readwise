#!/bin/sh
# Name: Readwise: remove
# Author: kindle-readwise
#
# Stops kindle-readwise and takes out its startup job and program. Its memory (state.json) stays
# in /var/local/kindle-readwise, so nothing is sent twice if it's installed again.

DEST=/var/local/kindle-readwise
JOB=/etc/upstart/kindle-readwise.conf

stop kindle-readwise >/dev/null 2>&1
if [ -f "$JOB" ]; then
	mntroot rw >/dev/null 2>&1
	rm -f "$JOB"
	mntroot ro >/dev/null 2>&1
	initctl reload-configuration >/dev/null 2>&1
fi
rm -f "$DEST/kindle-readwise" "$DEST/kindle-readwise.new"

if [ -f "$JOB" ]; then
	eips 1 2 "Readwise: couldn't remove the startup job." >/dev/null 2>&1
else
	eips 1 2 "Readwise is removed." >/dev/null 2>&1
fi
