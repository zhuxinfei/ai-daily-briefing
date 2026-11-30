package main

import (
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"briefing-v3/internal/store"
)

type repoRoundTripper func(*http.Request) (*http.Response, error)

func (f repoRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestHistoricalGitHubRedirectDeduplicatesByRepositoryID(t *testing.T) {
	t.Chdir(t.TempDir())
	const old = "https://github.com/kepano/obsidian-skills"
	const current = "https://github.com/obsidianmd/obsidian-skills"
	client := &http.Client{Transport: repoRoundTripper(func(req *http.Request) (*http.Response, error) {
		switch req.URL.String() {
		case "https://api.github.com/repos/kepano/obsidian-skills":
			return &http.Response{StatusCode: http.StatusMovedPermanently, Header: http.Header{"Location": {"https://api.github.com/repositories/1126947080"}}, Body: io.NopCloser(strings.NewReader(""))}, nil
		case "https://api.github.com/repositories/1126947080":
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"id":1126947080,"full_name":"obsidianmd/obsidian-skills"}`))}, nil
		default:
			t.Fatalf("unexpected request: %s", req.URL)
			return nil, nil
		}
	})}
	id, stop := fetchGitHubRepoID(t.Context(), client, "kepano/obsidian-skills", "")
	if id != 1126947080 || stop {
		t.Fatalf("resolve old URL: id=%d stop=%t", id, stop)
	}
	known := make(sentGitHubRepos)
	moved := &store.RawItem{URL: current, MetadataJSON: `{"repository_id":1126947080}`}
	oldIdentity := &store.RawItem{URL: old, MetadataJSON: moved.MetadataJSON}
	newRepoOnOldURL := &store.RawItem{URL: old, MetadataJSON: `{"repository_id":1234}`}
	sameName := &store.RawItem{URL: "https://github.com/another/obsidian-skills", MetadataJSON: `{"repository_id":5678}`}
	legacy := &store.RawItem{URL: old}
	recordSentGitHubRepos(known, []string{old}, []*store.RawItem{oldIdentity, sameName})
	sent := map[string]bool{old: true}
	got := dedupRawItemsBySent([]*store.RawItem{moved, newRepoOnOldURL, sameName, legacy}, sent, loadSentGitHubRepos())
	if !slices.Equal(got, []*store.RawItem{newRepoOnOldURL, sameName}) {
		t.Fatalf("wanted independent IDs only, got %v", got)
	}
}

func TestOpenSourceDraftRejectsUnselectedAndRepeatedRepositories(t *testing.T) {
	fresh := &store.RawItem{URL: "https://github.com/example/fresh", MetadataJSON: `{"repository_id":1234}`}
	alias := &store.RawItem{URL: "https://github.com/example/fresh-old", MetadataJSON: fresh.MetadataJSON}
	makeDraft := func(link string) *store.IssueItem {
		return &store.IssueItem{Section: store.SectionOpenSource, BodyMD: "[仓库](" + link + ")"}
	}
	unselected := makeDraft("https://github.com/example/previously-published")
	selected := makeDraft(fresh.URL)
	if got := keepSelectedOpenSourceDrafts([]*store.IssueItem{unselected, selected, makeDraft(alias.URL)}, []*store.RawItem{fresh, alias}); !slices.Equal(got, []*store.IssueItem{selected}) {
		t.Fatalf("wanted one approved repository, got %v", got)
	}
}
