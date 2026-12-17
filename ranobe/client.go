package ranobe

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DefaultBaseURL is the public API root.
const DefaultBaseURL = "https://ranobedb.org/api/v0"

// ImageBaseURL serves the cover art referenced by the API (the API returns
// image metadata; the bytes live on this CDN).
const ImageBaseURL = "https://images.ranobedb.org"

// coverURL builds the public URL for an image filename.
func coverURL(filename string) string {
	if filename == "" {
		return ""
	}
	return ImageBaseURL + "/" + filename
}

const (
	defaultTimeout = 30 * time.Second
	maxLimit       = 100 // API: default 24, max 100
	maxBody        = 16 << 20
)

// Client is a polite RanobeDB API client.
type Client struct {
	base    string
	hc      *http.Client
	limiter *Limiter
	retries int
	backoff time.Duration
}

// Option customizes a Client.
type Option func(*Client)

// WithBaseURL points the client at another API root (tests, mirrors).
func WithBaseURL(u string) Option { return func(c *Client) { c.base = strings.TrimSuffix(u, "/") } }

// WithHTTPClient replaces the underlying HTTP client.
func WithHTTPClient(hc *http.Client) Option { return func(c *Client) { c.hc = hc } }

// WithRateLimit sets the request budget (default 50 per minute, below the
// documented 60/min cap).
func WithRateLimit(requests int, per time.Duration) Option {
	return func(c *Client) { c.limiter = NewLimiter(requests, per) }
}

// WithRetries sets how many attempts a request gets (default 4).
func WithRetries(n int) Option {
	return func(c *Client) {
		if n > 0 {
			c.retries = n
		}
	}
}

// WithBackoff sets the base retry delay (default 500ms, doubled per attempt).
func WithBackoff(base time.Duration) Option { return func(c *Client) { c.backoff = base } }

// New builds a client with sane, polite defaults.
func New(opts ...Option) *Client {
	c := &Client{
		base:    DefaultBaseURL,
		hc:      &http.Client{Timeout: defaultTimeout},
		limiter: NewLimiter(50, time.Minute),
		retries: 4,
		backoff: 500 * time.Millisecond,
	}
	for _, o := range opts {
		o(c)
	}
	return c
}

// APIError is a non-retryable (or exhausted) HTTP failure.
type APIError struct {
	Status int
	URL    string
	Body   string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("ranobe: %s: HTTP %d: %s", e.URL, e.Status, e.Body)
}

func snippet(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 200 {
		s = s[:200] + "..."
	}
	return s
}

// getJSON is the private request driver: rate limit, retry with backoff on
// 429/5xx/network errors, honor Retry-After, decode JSON on success.
func (c *Client) getJSON(path string, query url.Values, dst any) error {
	u := c.base + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var lastErr error
	for attempt := 0; attempt < c.retries; attempt++ {
		c.limiter.Wait()
		req, err := http.NewRequest(http.MethodGet, u, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "paper-lantern/0.1")

		var retryAfter time.Duration
		resp, err := c.hc.Do(req)
		if err != nil {
			lastErr = err
		} else {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, maxBody))
			resp.Body.Close()
			switch {
			case resp.StatusCode == http.StatusOK:
				if err := json.Unmarshal(body, dst); err != nil {
					return fmt.Errorf("ranobe: %s: bad JSON: %w", u, err)
				}
				return nil
			case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
				lastErr = &APIError{Status: resp.StatusCode, URL: u, Body: snippet(body)}
				retryAfter = parseRetryAfter(resp.Header.Get("Retry-After"))
			default:
				return &APIError{Status: resp.StatusCode, URL: u, Body: snippet(body)}
			}
		}
		if attempt == c.retries-1 {
			break
		}
		delay := BackoffDelay(c.backoff, attempt)
		if retryAfter > delay {
			delay = retryAfter
		}
		time.Sleep(delay)
	}
	return fmt.Errorf("ranobe: %s: giving up after %d attempts: %w", u, c.retries, lastErr)
}

// parseRetryAfter understands both forms (seconds or HTTP date).
func parseRetryAfter(v string) time.Duration {
	if v == "" {
		return 0
	}
	if secs, err := strconv.Atoi(v); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}

func clampLimit(limit int) int {
	if limit <= 0 {
		return 24
	}
	if limit > maxLimit {
		return maxLimit
	}
	return limit
}

// SearchByName finds series whose title matches name (RanobeDB's own search).
func (c *Client) SearchByName(name string, limit int) ([]Series, error) {
	q := url.Values{}
	q.Set("q", name)
	q.Set("limit", strconv.Itoa(clampLimit(limit)))
	var resp seriesListResponse
	if err := c.getJSON("/series", q, &resp); err != nil {
		return nil, err
	}
	out := make([]Series, 0, len(resp.Series))
	for _, s := range resp.Series {
		out = append(out, s.toSeries())
	}
	return out, nil
}

// SearchByID loads one series with its full details (tags, staff, volumes).
func (c *Client) SearchByID(id int) (Series, error) {
	var resp seriesDetailResponse
	if err := c.getJSON("/series/"+strconv.Itoa(id), nil, &resp); err != nil {
		return Series{}, err
	}
	if resp.Series.ID == 0 {
		return Series{}, fmt.Errorf("ranobe: no series with id %d", id)
	}
	return resp.Series.toSeries(), nil
}

// ---- wire types (subset of the API docs, with the real-world wrappers) ----

type seriesListResponse struct {
	Series []listItem `json:"series"`
	Count  string     `json:"count"`
}

type listItem struct {
	ID        int     `json:"id"`
	Title     string  `json:"title"`
	Romaji    *string `json:"romaji"`
	TitleOrig *string `json:"title_orig"`
	NumBooks  int     `json:"c_num_books"`
	Book      *struct {
		Image *imageRef `json:"image"`
	} `json:"book"`
}

type imageRef struct {
	ID       int    `json:"id"`
	Filename string `json:"filename"`
}

func (l listItem) toSeries() Series {
	s := Series{
		ID:          l.ID,
		Title:       l.Title,
		TitleJA:     deref(l.TitleOrig),
		Romaji:      deref(l.Romaji),
		VolumeCount: l.NumBooks,
	}
	if l.Book != nil && l.Book.Image != nil {
		s.searchCover = coverURL(l.Book.Image.Filename)
	}
	return s
}

type seriesDetailResponse struct {
	Series detailItem `json:"series"`
}

type detailItem struct {
	ID                int     `json:"id"`
	Title             string  `json:"title"`
	Romaji            *string `json:"romaji"`
	TitleOrig         *string `json:"title_orig"`
	PublicationStatus string  `json:"publication_status"`
	WebNovel          *string `json:"web_novel"`
	Tags              []struct {
		Name  string `json:"name"`
		TType string `json:"ttype"`
	} `json:"tags"`
	Staff []struct {
		RoleType string `json:"role_type"`
		Name     string `json:"name"`
	} `json:"staff"`
	Books []struct {
		ID           int       `json:"id"`
		Title        string    `json:"title"`
		SortOrder    *int      `json:"sort_order"`
		CReleaseDate int64     `json:"c_release_date"`
		Image        *imageRef `json:"image"`
	} `json:"books"`
}

func (d detailItem) toSeries() Series {
	s := Series{
		ID:                d.ID,
		Title:             d.Title,
		TitleJA:           deref(d.TitleOrig),
		Romaji:            deref(d.Romaji),
		PublicationStatus: d.PublicationStatus,
		WebNovel:          deref(d.WebNovel),
	}
	var authors []string
	seen := map[string]bool{}
	for _, st := range d.Staff {
		if st.RoleType == "author" && st.Name != "" && !seen[st.Name] {
			seen[st.Name] = true
			authors = append(authors, st.Name)
		}
	}
	s.Author = strings.Join(authors, ", ")
	for _, t := range d.Tags {
		s.Tags = append(s.Tags, t.Name)
	}
	for i, b := range d.Books {
		num := i + 1
		if b.SortOrder != nil {
			num = *b.SortOrder
		}
		vol := Volume{
			ID:        b.ID,
			Title:     b.Title,
			Number:    num,
			ReleaseAt: unixToTime(b.CReleaseDate),
		}
		if b.Image != nil {
			vol.CoverURL = coverURL(b.Image.Filename)
		}
		s.Volumes = append(s.Volumes, vol)
	}
	s.VolumeCount = len(s.Volumes)
	return s
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// unixToTime accepts seconds or milliseconds (the API uses both somewhere).
func unixToTime(v int64) time.Time {
	if v <= 0 {
		return time.Time{}
	}
	if v > 1e12 {
		return time.UnixMilli(v).UTC()
	}
	return time.Unix(v, 0).UTC()
}
