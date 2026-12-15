// Package readwise talks to the Readwise Books API: the library, books and reading sessions.
//
// Batch endpoints answer 200 even when single items fail, so every batch call returns a result
// per item. List endpoints page with `next`, a full URL that is followed only on the same base.
// Errors name the method and the path only, so the token never ends up in a log.
package readwise

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DefaultBase is the API's address.
const DefaultBase = "https://readwise.io/books/api/v1/"

const (
	pageSize = 1000
	maxBatch = 10
	maxWait  = 10 * time.Second // a longer Retry-After isn't waited for: the Kindle is about to sleep
)

// ErrToken means Readwise refused the token.
var ErrToken = errors.New("Readwise refused the token")

// ItemError is Readwise refusing one item of a batch; the API itself was reachable.
type ItemError struct{ Code string }

func (e *ItemError) Error() string { return "Readwise couldn't add the book: " + e.Code }

// Book is a book in the Readwise library.
type Book struct {
	ID     int
	Title  string
	Author string
	Status string // unsorted, interested, want_to_read, currently_reading, finished, ...
	ASIN   string
	ISBN   string
}

// Session is a reading session already in Readwise.
type Session struct {
	ID, BookID int
	Start, End time.Time
	Format     string // ebook, audiobook, paper, or "" (a Readwise app timer)
}

// Device says what the session was read on.
type Device struct {
	Type   string `json:"type"`
	Vendor string `json:"vendor"`
	Model  string `json:"model"`
}

// NewSession is a session to add.
type NewSession struct {
	BookID         int     `json:"book_id"`
	StartedAt      string  `json:"started_at"`
	EndedAt        string  `json:"ended_at"`
	Format         string  `json:"format"`
	PercentAtStart float64 `json:"percent_at_start"`
	PercentAtEnd   float64 `json:"percent_at_end"`
	PausedSeconds  int     `json:"paused_seconds"`
	Device         Device  `json:"device"`
	PublishToFeed  bool    `json:"publish_to_feed"`
}

// ItemResult is what Readwise said about one item of a batch: an ID, or a Code when it failed.
type ItemResult struct {
	ID   int
	Code string
}

// Client calls the API.
type Client struct {
	Base      string
	Token     string
	HTTP      *http.Client
	UserAgent string
	sleep     func(time.Duration)
}

// Time formats a time the way the API takes it.
func Time(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }

type result struct {
	Status    string          `json:"status"`
	BookID    int             `json:"book_id"`
	SessionID int             `json:"session_id"`
	Error     json.RawMessage `json:"error"`
}

func (r result) code() string {
	var s string
	if json.Unmarshal(r.Error, &s) == nil && s != "" {
		return s
	}
	var obj struct {
		Code string `json:"code"`
	}
	if json.Unmarshal(r.Error, &obj) == nil && obj.Code != "" {
		return obj.Code
	}
	return "unknown_error"
}

// Library returns every book in the library except deleted ones.
func (c *Client) Library(ctx context.Context) ([]Book, error) {
	var raw []struct {
		ID      int    `json:"id"`
		Title   string `json:"title"`
		Author  string `json:"author"`
		Status  string `json:"status"`
		Product *struct {
			ASIN *string `json:"asin"`
			ISBN *string `json:"isbn"`
		} `json:"product"`
	}
	if err := c.pages(ctx, "books", url.Values{"limit": {strconv.Itoa(pageSize)}}, &raw); err != nil {
		return nil, err
	}
	books := make([]Book, 0, len(raw))
	for _, r := range raw {
		if r.Status == "deleted" {
			continue
		}
		b := Book{ID: r.ID, Title: r.Title, Author: r.Author, Status: r.Status}
		if b.Status == "" {
			b.Status = "unsorted"
		}
		if r.Product != nil {
			b.ASIN, b.ISBN = deref(r.Product.ASIN), deref(r.Product.ISBN)
		}
		books = append(books, b)
	}
	return books, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// AddBook adds a book by its ASIN, else by title and author. Only the product is sent: a book
// already in the library keeps its shelf and data (existing is true), a new one lands on Want
// to read.
func (c *Client) AddBook(ctx context.Context, asin, title, author string) (id int, existing bool, err error) {
	product := map[string]string{"asin": asin}
	if asin == "" {
		product = map[string]string{"title": title, "author": author}
	}
	body := map[string]any{"items": []any{map[string]any{"product": product}}}
	var res []result
	if err := c.batch(ctx, "POST", "books", body, 1, &res); err != nil {
		return 0, false, err
	}
	if res[0].Status == "error" || res[0].BookID == 0 {
		return 0, false, &ItemError{Code: res[0].code()}
	}
	return res[0].BookID, res[0].Status == "existing", nil
}

// SetStatus moves a book to another shelf.
func (c *Client) SetStatus(ctx context.Context, id int, status string) error {
	body := map[string]any{"items": []any{map[string]any{"id": id, "status": status}}}
	var res []result
	if err := c.batch(ctx, "PATCH", "books", body, 1, &res); err != nil {
		return err
	}
	if res[0].Status != "updated" {
		return fmt.Errorf("Readwise didn't move book %d: %s", id, res[0].code())
	}
	return nil
}

// Sessions lists the finished sessions of a book that started between after and before.
func (c *Client) Sessions(ctx context.Context, bookID int, after, before time.Time) ([]Session, error) {
	var raw []struct {
		ID        int     `json:"id"`
		BookID    int     `json:"book_id"`
		StartedAt string  `json:"started_at"`
		EndedAt   *string `json:"ended_at"`
		Format    string  `json:"format"`
	}
	params := url.Values{
		"book_ids":        {strconv.Itoa(bookID)},
		"started_after":   {Time(after)},
		"started_before":  {Time(before)},
		"include_deleted": {"false"},
		"limit":           {strconv.Itoa(pageSize)},
	}
	if err := c.pages(ctx, "sessions", params, &raw); err != nil {
		return nil, err
	}
	var out []Session
	for _, r := range raw {
		if r.EndedAt == nil {
			continue // still running in the Readwise app
		}
		start, err1 := time.Parse(time.RFC3339Nano, r.StartedAt)
		end, err2 := time.Parse(time.RFC3339Nano, *r.EndedAt)
		if err1 != nil || err2 != nil {
			return nil, fmt.Errorf("Readwise sent a session time it can't read")
		}
		out = append(out, Session{ID: r.ID, BookID: r.BookID, Start: start.UTC(), End: end.UTC(), Format: r.Format})
	}
	return out, nil
}

// AddSessions adds up to ten sessions and says, for each, its id or why it failed.
func (c *Client) AddSessions(ctx context.Context, items []NewSession) ([]ItemResult, error) {
	if len(items) > maxBatch {
		return nil, fmt.Errorf("at most %d sessions per request", maxBatch)
	}
	var res []result
	if err := c.batch(ctx, "POST", "sessions", map[string]any{"items": items}, len(items), &res); err != nil {
		return nil, err
	}
	out := make([]ItemResult, len(res))
	for i, r := range res {
		if r.SessionID != 0 && r.Status != "error" {
			out[i] = ItemResult{ID: r.SessionID}
		} else {
			out[i] = ItemResult{Code: r.code()}
		}
	}
	return out, nil
}

// batch sends a batch request and returns exactly count results: a short answer must not let an
// item pass as accepted.
func (c *Client) batch(ctx context.Context, method, path string, body any, count int, res *[]result) error {
	var data struct {
		Results []result `json:"results"`
	}
	if err := c.call(ctx, method, c.Base+path, body, &data); err != nil {
		return err
	}
	*res = data.Results
	for len(*res) < count {
		*res = append(*res, result{Status: "error", Error: json.RawMessage(`{"code":"no_result"}`)})
	}
	*res = (*res)[:count]
	return nil
}

// pages follows `next` links and gathers every page's results into out (a pointer to a slice).
func (c *Client) pages(ctx context.Context, path string, params url.Values, out any) error {
	var all []json.RawMessage
	next := c.Base + path + "?" + params.Encode()
	for next != "" {
		if !strings.HasPrefix(next, c.Base) {
			return errors.New("Readwise sent a next-page link to another host")
		}
		var page struct {
			Results []json.RawMessage `json:"results"`
			Next    *string           `json:"next"`
		}
		if err := c.call(ctx, "GET", next, nil, &page); err != nil {
			return err
		}
		all = append(all, page.Results...)
		next = deref(page.Next)
	}
	joined, _ := json.Marshal(all)
	return json.Unmarshal(joined, out)
}

func (c *Client) call(ctx context.Context, method, rawURL string, body, out any) error {
	path := rawURL
	if u, err := url.Parse(rawURL); err == nil {
		path = u.Path
	}
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return err
		}
	}
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, method, rawURL, bytes.NewReader(payload))
		if err != nil {
			return fmt.Errorf("%s %s: invalid request", method, path)
		}
		req.Header.Set("Authorization", "Token "+c.Token)
		req.Header.Set("Accept", "application/json")
		if c.UserAgent != "" {
			req.Header.Set("User-Agent", c.UserAgent)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := c.client().Do(req)
		if err != nil {
			return fmt.Errorf("%s %s: %w", method, path, unwrapURL(err))
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		resp.Body.Close()
		if err != nil {
			return fmt.Errorf("%s %s: %w", method, path, err)
		}
		switch {
		case resp.StatusCode == http.StatusTooManyRequests && attempt == 0:
			wait := retryAfter(resp.Header.Get("Retry-After"))
			if wait > maxWait {
				return fmt.Errorf("%s %s: Readwise asks to wait %s", method, path, wait)
			}
			c.wait(wait)
			continue
		case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
			return fmt.Errorf("%s %s: %w", method, path, ErrToken)
		case resp.StatusCode < 200 || resp.StatusCode > 299:
			return fmt.Errorf("%s %s: %d", method, path, resp.StatusCode)
		}
		if out == nil || len(bytes.TrimSpace(data)) == 0 {
			return nil
		}
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("%s %s: the answer isn't JSON", method, path)
		}
		return nil
	}
}

// unwrapURL drops the URL from a transport error; the error itself says enough.
func unwrapURL(err error) error {
	var uerr *url.Error
	if errors.As(err, &uerr) {
		return uerr.Err
	}
	return err
}

func (c *Client) client() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}

func (c *Client) wait(d time.Duration) {
	if c.sleep != nil {
		c.sleep(d)
		return
	}
	time.Sleep(d)
}

func retryAfter(v string) time.Duration {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n < 0 {
		return 5 * time.Second
	}
	return time.Duration(n) * time.Second
}
