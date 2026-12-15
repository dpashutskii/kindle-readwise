#!/bin/sh
# Name: Readwise: device facts
# Author: kindle-readwise
#
# Writes what kindle-readwise needs to know about this Kindle to readwise-facts.txt on the
# Kindle's storage. It reads only: nothing on the Kindle changes.

OUT=/mnt/us/readwise-facts.txt
REL=/mnt/us/extensions/kindle-readwise/kindle-readwise

section() { printf '\n== %s\n' "$1" >> "$OUT"; }
run() { section "$*"; sh -c "$*" >> "$OUT" 2>&1; }

# Runs a command that might wait forever, and stops it after two seconds.
brief() {
	section "$* (2 s)"
	sh -c "$*" >> "$OUT" 2>&1 &
	pid=$!
	sleep 2
	kill "$pid" 2>/dev/null
	wait "$pid" 2>/dev/null
}

: > "$OUT"
run 'date; date -u; uptime'
run 'uname -a; cat /etc/prettyversion.txt'
run 'df -h /var/local /mnt/us /tmp'
run 'mount | grep -e " /var/local " -e " /mnt/us " -e " /tmp " -e " / "'
run 'command -v sqlite3 lipc-wait-event lipc-get-prop lipc-set-prop eips mntroot initctl flock timeout'
run 'sqlite3 -version'
run 'lipc-get-prop com.lab126.wifid cmState'
run 'lipc-get-prop com.lab126.powerd status | head -20'
run 'ls -la /etc/upstart'
run "grep -h '^start on' /etc/upstart/*.conf | sort | uniq -c"
run "grep -l -e framework_ready -e lab126_gui /etc/upstart/*.conf"
run 'initctl list | sort | head -80'
brief 'lipc-wait-event'
brief 'lipc-wait-event -h'
run 'ls -la /var/local | head -40'
run 'ls -la /mnt/us/extensions'
run "ls -la $REL"
run "$REL version"
run "cp $REL /tmp/krw-test && chmod +x /tmp/krw-test && /tmp/krw-test version; rm -f /tmp/krw-test"
run "cp $REL /var/local/krw-test && chmod +x /var/local/krw-test && /var/local/krw-test version; rm -f /var/local/krw-test"
run "cat /etc/upstart/kindle-readwise.conf"
run "status kindle-readwise"

command -v eips >/dev/null 2>&1 && eips 1 1 "Readwise facts saved. Plug the Kindle into the Mac." >/dev/null 2>&1
