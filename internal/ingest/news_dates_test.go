package ingest

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"briefing-v3/internal/store"
)

type undatedFeedTransport struct{}

func (undatedFeedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	const body = `<rss version="2.0"><channel><title>Test feed</title><item><title>Story with no timestamp</title><link>https://example.test/story</link></item></channel></rss>`
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
}

func TestNewsFeedsDoNotTreatFetchTimeAsPublishTime(t *testing.T) {
	for _, tc := range []struct {
		name, config string
		newSource    func(*store.Source) (Source, error)
	}{
		{"RSS", `{"url":"https://example.test/feed"}`, newRSSSource},
		{"Google News", `{"query":"fixture"}`, newGoogleNewsSource},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src, err := tc.newSource(&store.Source{ConfigJSON: tc.config})
			if err != nil {
				t.Fatal(err)
			}
			client := &http.Client{Transport: undatedFeedTransport{}}
			switch s := src.(type) {
			case *rssSource:
				s.parser.Client = client
			case *gnewsSource:
				s.parser.Client = client
			}
			items, err := src.Fetch(t.Context())
			if err != nil || len(items) != 1 {
				t.Fatalf("fetch: got %d items, %v", len(items), err)
			}
			if !items[0].PublishedAt.IsZero() || items[0].FetchedAt.IsZero() {
				t.Fatalf("wanted an unknown publication time and a known fetch time, got %+v", items[0])
			}
		})
	}
}
