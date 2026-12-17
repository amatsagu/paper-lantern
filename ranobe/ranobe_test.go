package ranobe

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

func testClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return New(
		WithBaseURL(srv.URL),
		WithRateLimit(100000, time.Minute), // no actual waiting in tests
		WithRetries(3),
		WithBackoff(time.Millisecond),
	)
}

func TestSearchByName(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/series" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if q := r.URL.Query().Get("q"); q != "7th Time Loop" {
			t.Errorf("q = %q", q)
		}
		if l := r.URL.Query().Get("limit"); l != "5" {
			t.Errorf("limit = %q", l)
		}
		w.Write([]byte(`{"series":[{"id":11430,"title":"7th Time Loop: The Villainess Enjoys a Carefree Life","romaji":null,"title_orig":"ループ7回目","c_num_books":7,"book":{"image":{"id":30523,"filename":"qFDJdNTWwF4o1kQ6.jpg"}}}],"count":"1"}`))
	})
	got, err := c.SearchByName("7th Time Loop", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != 11430 || got[0].TitleJA != "ループ7回目" || got[0].VolumeCount != 7 {
		t.Fatalf("unexpected mapping: %+v", got)
	}
	if got[0].CoverURL() != "https://images.ranobedb.org/qFDJdNTWwF4o1kQ6.jpg" {
		t.Fatalf("search cover url: %q", got[0].CoverURL())
	}
}

func TestSearchByID(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/series/42" {
			t.Errorf("path = %s", r.URL.Path)
		}
		w.Write([]byte(`{"series":{
			"id":42,"title":"English Title","title_orig":"日本語タイトル","romaji":"Romaji Title",
			"publication_status":"ongoing","web_novel":"https://example.com/webnovel",
			"tags":[{"id":1,"name":"fantasy","ttype":"genre"},{"id":2,"name":"romance","ttype":"tag"}],
			"staff":[
				{"role_type":"author","name":"Jane Doe"},
				{"role_type":"artist","name":"Draw Person"},
				{"role_type":"author","name":"Jane Doe"}
			],
			"books":[
				{"id":101,"title":"Vol 1","sort_order":null,"c_release_date":1765500000,"image":{"id":9,"filename":"cover.jpg"}},
				{"id":102,"title":"Vol 2","sort_order":2,"c_release_date":1765600000000,"image":{"id":10,"filename":"cover2.jpg"}},
				{"id":103,"title":"Vol 3","sort_order":3,"c_release_date":0}
			]
		}}`))
	})
	got, err := c.SearchByID(42)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != 42 || got.Title != "English Title" || got.TitleJA != "日本語タイトル" || got.Romaji != "Romaji Title" {
		t.Fatalf("titles: %+v", got)
	}
	if got.Author != "Jane Doe" {
		t.Fatalf("author = %q (duplicates/invalid roles must be filtered)", got.Author)
	}
	if len(got.Tags) != 2 || got.Tags[0] != "fantasy" {
		t.Fatalf("tags: %v", got.Tags)
	}
	if len(got.Volumes) != 3 || got.VolumeCount != 3 {
		t.Fatalf("volumes: %+v count=%d", got.Volumes, got.VolumeCount)
	}
	if got.Volumes[0].Number != 1 {
		t.Fatalf("null sort_order should fall back to position, got %d", got.Volumes[0].Number)
	}
	if got.Volumes[1].Number != 2 || !got.Volumes[1].ReleaseAt.After(got.Volumes[0].ReleaseAt) {
		t.Fatalf("volume 2 wrong: %+v", got.Volumes[1])
	}
	if got.WebNovel == "" || got.PublicationStatus != "ongoing" {
		t.Fatalf("extra fields: %+v", got)
	}
	if got.Volumes[0].CoverURL != "https://images.ranobedb.org/cover.jpg" {
		t.Fatalf("volume 1 cover url: %q", got.Volumes[0].CoverURL)
	}
	if got.Volumes[2].CoverURL != "" {
		t.Fatalf("volume without image must have empty cover, got %q", got.Volumes[2].CoverURL)
	}
	if got.CoverURL() != "https://images.ranobedb.org/cover2.jpg" {
		t.Fatalf("series cover should be the latest volume cover, got %q", got.CoverURL())
	}
}

func TestRetryThenSuccess(t *testing.T) {
	var attempts atomic.Int32
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		if n < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			w.Write([]byte(`busy`))
			return
		}
		w.Write([]byte(`{"series":[],"count":"0"}`))
	})
	if _, err := c.SearchByName("x", 1); err != nil {
		t.Fatal(err)
	}
	if n := attempts.Load(); n != 3 {
		t.Fatalf("expected 3 attempts, got %d", n)
	}
}

func TestNoRetryOnNotFound(t *testing.T) {
	var attempts atomic.Int32
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		http.NotFound(w, r)
	})
	_, err := c.SearchByID(999)
	if err == nil {
		t.Fatal("expected error")
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != 404 {
		t.Fatalf("expected APIError 404, got %v", err)
	}
	if n := attempts.Load(); n != 1 {
		t.Fatalf("404 must not be retried, got %d attempts", n)
	}
}

func TestBackoffBounds(t *testing.T) {
	base := 100 * time.Millisecond
	for attempt := 0; attempt < 4; attempt++ {
		d := base << attempt
		for i := 0; i < 20; i++ {
			got := BackoffDelay(base, attempt)
			if got < d/2 || got >= 3*d/2 {
				t.Fatalf("attempt %d: %v outside [%v, %v)", attempt, got, d/2, 3*d/2)
			}
		}
	}
}

func TestLimiterInterval(t *testing.T) {
	if got := NewLimiter(60, time.Minute).Interval(); got != time.Second {
		t.Fatalf("60/min interval = %v", got)
	}
	if got := NewLimiter(2000, time.Second).Interval(); got != 500*time.Microsecond {
		t.Fatalf("2000/s interval = %v", got)
	}
}

func TestLiveRanobeDB(t *testing.T) {
	if os.Getenv("RANOBE_LIVE") == "" {
		t.Skip("set RANOBE_LIVE=1 to query the real RanobeDB")
	}
	c := New()
	hits, err := c.SearchByName("7th Time Loop", 3)
	if err != nil || len(hits) == 0 {
		t.Fatalf("search: %v %v", hits, err)
	}
	full, err := c.SearchByID(hits[0].ID)
	if err != nil || full.Title == "" || len(full.Volumes) == 0 {
		t.Fatalf("by id: %+v %v", full, err)
	}
	t.Logf("live: %q (%d volumes, author %q, %d tags)", full.Title, len(full.Volumes), full.Author, len(full.Tags))
}
