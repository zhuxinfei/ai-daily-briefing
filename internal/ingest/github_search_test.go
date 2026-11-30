package ingest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"briefing-v3/internal/store"
)

func TestGitHubSearchFetch(t *testing.T) {
	before := time.Now().UTC()
	cutoff := before.AddDate(0, 0, -14).Format(time.DateOnly)
	recent := before.Add(-time.Hour).Format(time.RFC3339)
	stale := before.AddDate(0, 0, -15).Format(time.RFC3339)
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodGet || r.URL.Path != "/search/repositories" || r.Header.Get("Authorization") != "" {
			t.Errorf("unexpected request: %s %s (Authorization present: %t)", r.Method, r.URL, r.Header.Get("Authorization") != "")
		}
		want := url.Values{
			"q":        {"topic:machine-learning stars:>=5000 pushed:>=" + cutoff + " fork:false archived:false"},
			"sort":     {"stars"},
			"order":    {"desc"},
			"per_page": {"25"},
		}
		if got := r.URL.Query(); !reflect.DeepEqual(got, want) {
			t.Errorf("query = %v, want %v", got, want)
		}
		w.Header().Set("Link", `<`+r.URL.Path+`?page=2>; rel="next"`)
		fmt.Fprintf(w, `{"items":[
			{"full_name":"org/stale","stargazers_count":9000,"pushed_at":%q},
			{"full_name":"org/fork","stargazers_count":8000,"pushed_at":%q,"fork":true},
			{"full_name":"org/archived","stargazers_count":7000,"pushed_at":%q,"archived":true},
			{"full_name":"org/..","stargazers_count":6000,"pushed_at":%q},
			{"full_name":"org/no-push","stargazers_count":6000},
			{"id":12345,"full_name":"org/current","description":" A project ","language":"Go","stargazers_count":5000,"forks_count":17,"pushed_at":%q},
			{"full_name":"org/low-stars","stargazers_count":4999,"pushed_at":%q}
		]}`, stale, recent, recent, recent, recent, recent)
	}))
	defer srv.Close()

	src, err := Build(&store.Source{
		ID: 7, DomainID: "ai", Type: "github_search", Name: "Machine learning",
		ConfigJSON: fmt.Sprintf(`{"url":%q,"topic":"machine-learning"}`, srv.URL+"/search/repositories"),
	})
	if err != nil {
		t.Fatal(err)
	}
	items, err := src.Fetch(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 1 || len(items) != 1 {
		t.Fatalf("got %d requests and %d items, want one of each", requests.Load(), len(items))
	}
	got := items[0]
	if got.DomainID != "ai" || got.SourceID != 7 || got.ExternalID != "org/current#12345" ||
		got.URL != "https://github.com/org/current" || got.Title != "org/current" || got.Author != "org" || got.Content != "A project" {
		t.Errorf("unexpected RawItem: %+v", got)
	}
	if got.PublishedAt != got.FetchedAt || got.FetchedAt.Before(before) || got.FetchedAt.After(time.Now()) || got.FetchedAt.Location() != time.UTC {
		t.Errorf("timestamps are not a UTC fetch snapshot: published %v, fetched %v", got.PublishedAt, got.FetchedAt)
	}
	var metadata map[string]any
	if err := json.Unmarshal([]byte(got.MetadataJSON), &metadata); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"language": "Go", "stars_total": float64(5000), "forks": float64(17), "repository_id": float64(12345)}
	if !reflect.DeepEqual(metadata, want) {
		t.Errorf("metadata = %v, want %v", metadata, want)
	}
}
