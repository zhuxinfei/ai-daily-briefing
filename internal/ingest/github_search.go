package ingest

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"briefing-v3/internal/store"
)

var (
	githubSearchTopic = regexp.MustCompile(`^[a-z0-9-]+$`)
	githubSearchSlug  = regexp.MustCompile(`^[A-Za-z0-9-]+/[A-Za-z0-9_.-]+$`)
)

type githubSearchSource struct {
	row   *store.Source
	url   url.URL
	topic string
	hc    *http.Client
}

func newGitHubSearchSource(row *store.Source) (Source, error) {
	var cfg struct {
		URL   string `json:"url"`
		Topic string `json:"topic"`
	}
	if err := json.Unmarshal([]byte(row.ConfigJSON), &cfg); err != nil {
		return nil, fmt.Errorf("github_search: parse ConfigJSON: %w", err)
	}
	target, err := url.Parse(cfg.URL)
	if err != nil || target.Hostname() == "" || target.User != nil || (target.Scheme != "https" && target.Scheme != "http") {
		return nil, fmt.Errorf("github_search: ConfigJSON.url must be an absolute HTTP(S) URL without credentials")
	}
	topic := strings.TrimSpace(cfg.Topic)
	if !githubSearchTopic.MatchString(topic) {
		return nil, fmt.Errorf("github_search: ConfigJSON.topic must contain only lowercase letters, digits, and hyphens")
	}
	return &githubSearchSource{
		row: row, url: *target, topic: topic,
		hc: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
	}, nil
}

func (s *githubSearchSource) ID() int64    { return s.row.ID }
func (s *githubSearchSource) Type() string { return s.row.Type }
func (s *githubSearchSource) Name() string { return s.row.Name }

func (s *githubSearchSource) Fetch(ctx context.Context) ([]*store.RawItem, error) {
	const minStars, limit = 5000, 25
	// GitHub's date-only qualifier starts at midnight UTC.
	cutoff := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -14)
	target := s.url
	target.RawQuery = url.Values{
		"q":        {fmt.Sprintf("topic:%s stars:>=%d pushed:>=%s fork:false archived:false", s.topic, minStars, cutoff.Format(time.DateOnly))},
		"sort":     {"stars"},
		"order":    {"desc"},
		"per_page": {fmt.Sprint(limit)},
	}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("github_search: new request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "briefing-ingest")
	resp, err := s.hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("github_search: fetch: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("github_search: unexpected status %d", resp.StatusCode)
	}
	var result struct {
		Items []struct {
			ID          int64  `json:"id"`
			FullName    string `json:"full_name"`
			Description string `json:"description"`
			Language    string `json:"language"`
			Stars       int    `json:"stargazers_count"`
			Forks       int    `json:"forks_count"`
			PushedAt    string `json:"pushed_at"`
			Fork        bool   `json:"fork"`
			Archived    bool   `json:"archived"`
		} `json:"items"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&result); err != nil {
		return nil, fmt.Errorf("github_search: decode response: %w", err)
	}

	now := time.Now().UTC()
	items := make([]*store.RawItem, 0, min(len(result.Items), limit))
	for _, repo := range result.Items[:min(len(result.Items), limit)] {
		if repo.Fork || repo.Archived || repo.Stars < minStars || !githubSearchSlug.MatchString(repo.FullName) {
			continue
		}
		owner, name, _ := strings.Cut(repo.FullName, "/")
		if name == "." || name == ".." {
			continue
		}
		pushed, err := time.Parse(time.RFC3339, repo.PushedAt)
		if err != nil || pushed.Before(cutoff) {
			continue
		}
		meta, _ := json.Marshal(map[string]any{
			"language": repo.Language, "stars_total": repo.Stars, "forks": repo.Forks, "repository_id": repo.ID,
		})
		items = append(items, &store.RawItem{
			DomainID: s.row.DomainID, SourceID: s.row.ID,
			ExternalID: githubRepoExternalID(repo.FullName, repo.ID), URL: "https://github.com/" + repo.FullName,
			Title: repo.FullName, Author: owner, Content: strings.TrimSpace(repo.Description),
			PublishedAt: now, FetchedAt: now, MetadataJSON: string(meta),
		})
	}
	return items, nil
}

func init() {
	Register("github_search", newGitHubSearchSource)
}
