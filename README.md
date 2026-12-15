# kindle-readwise

Sends your reading on a Kindle to [Readwise Books](https://readwise.io) as reading sessions:
which book, when, and how far you got. It reads the books you bought from Amazon in the Kindle's
own reader, with no other reader app and nothing done to the books.

A minute after you put the Kindle to sleep, the session is in Readwise. Without Wi-Fi, sessions
wait on the Kindle and go out when it's back.

## What it needs

- A jailbroken Kindle that runs scriptlets from the library: a `.sh` file in `documents/` with a
  `# Name:` line shows up as a library item and runs when you open it.
- A Readwise account and your access token from <https://readwise.io/access_token>.

Tested on a Kindle Paperwhite with firmware 5.18.

## How it works

The Kindle's reader writes a line to its system log when a book opens or closes and when a page
turns, with the position in the book. kindle-readwise runs in the background, and when the
screensaver comes up it reads the new lines and turns each stretch of reading into a session:

- from opening the book to closing it (going to sleep closes it, so every sleep ends a session);
- skipped if no page was turned, or if it was under a minute of reading;
- a gap of more than 5 minutes without a page turn counts as 5 minutes, and the rest is paused
  (you fell asleep with it on).

The log has positions, not percentages. The Kindle's catalog stores the percentage for the place
a book was last closed, and that pair gives the book's length, so each session is sent with the
percentage at its start and end.

Books are found in your Readwise library by a link you set, then by ASIN, then by title and
author. A book that isn't in your library yet is added, and a book on Unsorted, Interested or
Want to read moves to Currently reading with its first session. If two books in your library
could match (two editions, say), nothing is guessed: the sessions wait and "sync now" names
both, so you can add a link.

Before sending, it checks Readwise for a session of the same book that overlaps, so nothing is
sent twice.

## Setup

1. Download the zip from the [latest release](https://github.com/dpashutskii/kindle-readwise/releases/latest)
   and unpack it. Copy what's inside its `kindle-readwise` folder to the Kindle's storage:
   `extensions/kindle-readwise/` and four files in `documents/`.
2. In `extensions/kindle-readwise/`, copy `config.example.txt` to `config.txt` and put your
   Readwise token in it. Set `feed = yes` if new sessions should show in your Readwise feed.
3. Eject the Kindle. In the library, open **Readwise: dry run**. It sends nothing and writes
   `dry-run.txt` next to `config.txt`, with each session it found and the book it would go to.
4. If that looks right, open **Readwise: install**. It copies the program to the Kindle's own
   storage and adds a startup job, so it runs after every restart. On the first run it sends
   the reading still in the Kindle's logs, usually the last few weeks.
5. Read, put the Kindle to sleep, and look in Readwise a minute later.

**Readwise: sync now** sends what's waiting and shows the result on screen. `status.txt` next
to `config.txt` always has the last sync, what's waiting and why, and recent problems.

## Linking a book

When a book waits with "matches Readwise books 1234 and 1235", add a line to `config.txt`:

```
link B00EXAMPLE = 1235
```

The first part is the Kindle's id for the book (the ASIN for books from Amazon), as the message
shows it. The number is the Readwise book's.

## Removing it

Open **Readwise: remove**. It stops the program and takes out its startup job and program. Its
memory of what was sent stays in `/var/local/kindle-readwise/state.json`, so a reinstall
doesn't send anything twice. Then delete `extensions/kindle-readwise/` and the four
`Readwise: …` files in `documents/`.

## Privacy

kindle-readwise talks only to Readwise, with your token, and only to send sessions and look up
books. The token stays in `config.txt` on your Kindle and never goes into a log. It doesn't
turn Wi-Fi on.

## Building

Needs Go. `make test` runs the tests; `make kindle` builds the release into `dist/`.

## License

MIT
