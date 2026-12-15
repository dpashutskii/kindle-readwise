package readwise

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type handler func(w http.ResponseWriter, r *http.Request, body string)

func server(t *testing.T, h handler) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Token tok-secret-123" {
			t.Errorf("Authorization %q", got)
		}
		b, _ := io.ReadAll(r.Body)
		h(w, r, string(b))
	}))
	t.Cleanup(srv.Close)
	return &Client{Base: srv.URL + "/books/api/v1/", Token: "tok-secret-123", HTTP: srv.Client(), sleep: func(time.Duration) {}}
}

func TestLibraryPages(t *testing.T) {
	var c *Client
	c = server(t, func(w http.ResponseWriter, r *http.Request, _ string) {
		switch {
		case r.URL.Path == "/books/api/v1/books" && r.URL.Query().Get("page") == "":
			if r.URL.Query().Get("limit") != "1000" {
				t.Errorf("limit %q", r.URL.Query().Get("limit"))
			}
			io.WriteString(w, `{"results":[{"id":1,"title":"Test Book","author":"Jane Austen","status":"want_to_read","product":{"asin":"B0TESTBOOK1","isbn":null}},{"id":2,"status":"deleted"}],"next":"`+c.Base+`books?page=2"}`)
		case r.URL.Query().Get("page") == "2":
			io.WriteString(w, `{"results":[{"id":3,"title":"Other","author":"","status":"unsorted","product":null}],"next":null}`)
		default:
			t.Errorf("unexpected %s", r.URL)
		}
	})
	books, err := c.Library(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(books) != 2 || books[0] != (Book{ID: 1, Title: "Test Book", Author: "Jane Austen", Status: "want_to_read", ASIN: "B0TESTBOOK1"}) || books[1].ID != 3 {
		t.Fatalf("got %+v", books)
	}
}

func TestLibraryRefusesOtherHosts(t *testing.T) {
	c := server(t, func(w http.ResponseWriter, r *http.Request, _ string) {
		io.WriteString(w, `{"results":[],"next":"https://example.com/books?page=2"}`)
	})
	if _, err := c.Library(context.Background()); err == nil {
		t.Fatal("followed a next link to another host")
	}
}

func TestAddSessionsShortAnswer(t *testing.T) {
	c := server(t, func(w http.ResponseWriter, r *http.Request, body string) {
		var got struct{ Items []NewSession }
		if r.Method != "POST" || r.URL.Path != "/books/api/v1/sessions" || json.Unmarshal([]byte(body), &got) != nil || len(got.Items) != 3 {
			t.Errorf("%s %s %s", r.Method, r.URL.Path, body)
		}
		io.WriteString(w, `{"results":[{"status":"created","session_id":11},{"status":"error","error":{"code":"invalid_value"}}]}`)
	})
	got, err := c.AddSessions(context.Background(), make([]NewSession, 3))
	if err != nil {
		t.Fatal(err)
	}
	want := []ItemResult{{ID: 11}, {Code: "invalid_value"}, {Code: "no_result"}}
	if len(got) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("got %+v", got)
	}
}

func TestAddSessionsAtMostTen(t *testing.T) {
	c := server(t, func(w http.ResponseWriter, r *http.Request, _ string) { t.Error("sent") })
	if _, err := c.AddSessions(context.Background(), make([]NewSession, 11)); err == nil {
		t.Fatal("11 items accepted")
	}
}

func TestTokenRefused(t *testing.T) {
	c := server(t, func(w http.ResponseWriter, r *http.Request, _ string) { w.WriteHeader(401) })
	_, err := c.Library(context.Background())
	if !errors.Is(err, ErrToken) {
		t.Fatalf("got %v", err)
	}
	if strings.Contains(err.Error(), "tok-secret-123") {
		t.Fatalf("error shows the token: %v", err)
	}
}

func TestRetryAfter(t *testing.T) {
	calls := 0
	c := server(t, func(w http.ResponseWriter, r *http.Request, _ string) {
		calls++
		if calls == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(429)
			return
		}
		io.WriteString(w, `{"results":[],"next":null}`)
	})
	var waited []time.Duration
	c.sleep = func(d time.Duration) { waited = append(waited, d) }
	if _, err := c.Library(context.Background()); err != nil || calls != 2 || len(waited) != 1 || waited[0] != time.Second {
		t.Fatalf("err %v calls %d waited %v", err, calls, waited)
	}

	c2 := server(t, func(w http.ResponseWriter, r *http.Request, _ string) { w.WriteHeader(429) })
	if _, err := c2.Library(context.Background()); err == nil {
		t.Fatal("no error after a second 429")
	}
}

func TestNewSessionJSON(t *testing.T) {
	s := NewSession{BookID: 5, StartedAt: "2026-11-08T19:23:54Z", EndedAt: "2026-11-08T19:38:50Z", Format: "ebook",
		PercentAtStart: 0.385, PercentAtEnd: 0.3928, PausedSeconds: 30,
		Device: Device{Type: "E-Reader", Vendor: "Amazon", Model: "Kindle Paperwhite"}, PublishToFeed: true}
	b, _ := json.Marshal(s)
	want := `{"book_id":5,"started_at":"2026-11-08T19:23:54Z","ended_at":"2026-11-08T19:38:50Z","format":"ebook","percent_at_start":0.385,"percent_at_end":0.3928,"paused_seconds":30,"device":{"type":"E-Reader","vendor":"Amazon","model":"Kindle Paperwhite"},"publish_to_feed":true}`
	if string(b) != want {
		t.Fatalf("got\n%s\nwant\n%s", b, want)
	}
}

func TestAddBookSendsOnlyProduct(t *testing.T) {
	var bodies []string
	c := server(t, func(w http.ResponseWriter, r *http.Request, body string) {
		bodies = append(bodies, body)
		if len(bodies) == 1 {
			io.WriteString(w, `{"results":[{"status":"created","book_id":77}]}`)
		} else {
			io.WriteString(w, `{"results":[{"status":"existing","book_id":78}]}`)
		}
	})
	id, existing, err := c.AddBook(context.Background(), "B0TESTBOOK1", "Test Book", "Austen, Jane")
	if err != nil || id != 77 || existing {
		t.Fatalf("got %d %v %v", id, existing, err)
	}
	id, existing, err = c.AddBook(context.Background(), "", "Тихий дом", "Анна Петрова")
	if err != nil || id != 78 || !existing {
		t.Fatalf("got %d %v %v", id, existing, err)
	}
	want := []string{
		`{"items":[{"product":{"asin":"B0TESTBOOK1"}}]}`,
		`{"items":[{"product":{"author":"Анна Петрова","title":"Тихий дом"}}]}`,
	}
	for i := range want {
		if bodies[i] != want[i] {
			t.Fatalf("body %d\n%s\nwant\n%s", i, bodies[i], want[i])
		}
	}
}

func TestAddBookError(t *testing.T) {
	c := server(t, func(w http.ResponseWriter, r *http.Request, _ string) {
		io.WriteString(w, `{"results":[{"status":"error","error":"not_found"}]}`)
	})
	_, _, err := c.AddBook(context.Background(), "B0TESTBOOK1", "", "")
	var item *ItemError
	if !errors.As(err, &item) || item.Code != "not_found" || !strings.Contains(err.Error(), "not_found") {
		t.Fatalf("got %v", err)
	}
}

func TestSetStatus(t *testing.T) {
	c := server(t, func(w http.ResponseWriter, r *http.Request, body string) {
		if r.Method != "PATCH" || body != `{"items":[{"id":5,"status":"currently_reading"}]}` {
			t.Errorf("%s %s", r.Method, body)
		}
		io.WriteString(w, `{"results":[{"status":"updated"}]}`)
	})
	if err := c.SetStatus(context.Background(), 5, "currently_reading"); err != nil {
		t.Fatal(err)
	}
}

func TestSessionsOnlyEnded(t *testing.T) {
	after := time.Date(2026, 11, 7, 19, 23, 54, 0, time.UTC)
	c := server(t, func(w http.ResponseWriter, r *http.Request, _ string) {
		q := r.URL.Query()
		if r.URL.Path != "/books/api/v1/sessions" || q.Get("book_ids") != "5" || q.Get("started_after") != "2026-11-07T19:23:54Z" || q.Get("include_deleted") != "false" {
			t.Errorf("query %s", r.URL)
		}
		io.WriteString(w, `{"results":[{"id":1,"book_id":5,"started_at":"2026-11-08T02:51:00.123Z","ended_at":"2026-11-08T02:57:00+00:00","format":"audiobook"},{"id":2,"book_id":5,"started_at":"2026-11-08T03:34:00Z","ended_at":null}],"next":null}`)
	})
	got, err := c.Sessions(context.Background(), 5, after, after.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) == 1 && got[0].Format != "audiobook" {
		t.Fatalf("format %q", got[0].Format)
	}
	if len(got) != 1 || got[0].ID != 1 || !got[0].End.Equal(time.Date(2026, 11, 8, 2, 57, 0, 0, time.UTC)) {
		t.Fatalf("got %+v", got)
	}
}
