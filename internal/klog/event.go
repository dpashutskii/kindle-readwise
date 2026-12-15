// Package klog reads the Kindle's system log and turns the lines that matter into events:
// a book opened or closed, a page turned, which book it was, and the screen going to sleep or
// waking up.
package klog

import "time"

// Kind is what a log line says happened.
type Kind int

const (
	Open  Kind = iota + 1 // the reader opened a book, at Pos
	Close                 // the reader closed it, at Pos, for Method
	Turn                  // a page was turned
	Key                   // the reader named the book it has open (Key)
	Wake                  // the screensaver went away
	Sleep                 // the screensaver came up
	Clock                 // a line that only says what UTC time its local stamp was
)

func (k Kind) String() string {
	switch k {
	case Open:
		return "open"
	case Close:
		return "close"
	case Turn:
		return "turn"
	case Key:
		return "key"
	case Wake:
		return "wake"
	case Sleep:
		return "sleep"
	case Clock:
		return "clock"
	}
	return "unknown"
}

// Event is one thing that happened, at a time in UTC.
type Event struct {
	Kind   Kind      `json:"kind"`
	At     time.Time `json:"at"`
	Pos    int       `json:"pos,omitempty"`
	Method string    `json:"method,omitempty"`
	Key    string    `json:"key,omitempty"`
}

// Raw is an event as read from one line, before its time is settled. Lines that carry an epoch
// time have At set from it; the others only have the syslog stamp, which is local time.
type Raw struct {
	Event
	Local    time.Time // the syslog stamp, read as if it were UTC
	HasEpoch bool
}
