// Package ranobe talks to RanobeDB's public API v0
// (https://ranobedb.org/api/v0): search series by name, id or tag and map the
// responses into a small, stable set of types.
//
// The client is polite by construction: requests are evenly spaced below
// RanobeDB's documented 60/min cap and failed requests are retried with
// exponential backoff plus jitter.
package ranobe

import "time"

// Series is one light-novel series as RanobeDB knows it.
//
// SearchByName fills the list-level fields (ID, Title, TitleJA, Romaji,
// VolumeCount, CoverURL); SearchByID fills everything, including Author, Tags
// and Volumes (each with its own CoverURL).
type Series struct {
	ID                int       `json:"id"`
	Title             string    `json:"title"`    // English title
	TitleJA           string    `json:"title_ja"` // Japanese title
	Romaji            string    `json:"romaji"`
	Author            string    `json:"author"`
	VolumeCount       int       `json:"volume_count"`
	Tags              []string  `json:"tags"`
	Volumes           []Volume  `json:"volumes"`
	PublicationStatus string    `json:"publication_status"`
	WebNovel          string    `json:"web_novel"` // web-novel origin, if adapted from one

	// searchCover is the list-level cover from a search result, used when
	// Volumes have not been loaded.
	searchCover string
}

// CoverURL returns the cover of the latest volume (newest volume number that
// has one). For search results, where Volumes are not loaded, it falls back to
// the cover reported by the search endpoint.
func (s Series) CoverURL() string {
	var latest Volume
	found := false
	for _, v := range s.Volumes {
		if v.CoverURL == "" {
			continue
		}
		if !found || v.Number >= latest.Number {
			latest, found = v, true
		}
	}
	if found {
		return latest.CoverURL
	}
	return s.searchCover
}

// Volume is one book of a series.
type Volume struct {
	ID        int       `json:"id"`     // RanobeDB book id
	Title     string    `json:"title"`
	Number    int       `json:"number"` // release order inside the series
	ReleaseAt time.Time `json:"release_at"`
	CoverURL  string    `json:"cover_url"` // https://images.ranobedb.org/<filename>
}
