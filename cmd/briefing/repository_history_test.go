package main

import (
	"os"
	"slices"
	"testing"

	"briefing-v3/internal/store"
)

func TestPublishedRepositoryIdentitySurvivesRenameAndURLReuse(t *testing.T) {
	t.Chdir(t.TempDir())
	const old = "https://github.com/example/original"
	const current = "https://github.com/moved/renamed"
	known := make(sentGitHubRepos)
	moved := &store.RawItem{URL: current, MetadataJSON: `{"repository_id":1111}`}
	original := &store.RawItem{URL: old, MetadataJSON: moved.MetadataJSON}
	replacement := &store.RawItem{URL: old, MetadataJSON: `{"repository_id":2222}`}
	sameName := &store.RawItem{URL: "https://github.com/another/original", MetadataJSON: `{"repository_id":3333}`}
	recordSentGitHubRepos(known, []string{old}, []*store.RawItem{original, sameName})
	sent := map[string]bool{old: true}
	got := dedupRawItemsBySent([]*store.RawItem{moved, replacement, sameName}, sent, prepareSentGitHubRepos(sent))
	if !slices.Equal(got, []*store.RawItem{replacement, sameName}) {
		t.Fatalf("wanted independent repo IDs only, got %v", got)
	}
}

func TestLegacyURLsDoNotAdoptCurrentOccupantID(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Mkdir("data", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sentGitHubReposPath, []byte(`{"example/old":[2222]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	sent := map[string]bool{
		"https://github.com/example/old":            true,
		"https://github.com/kepano/obsidian-skills": true,
	}
	replacement := &store.RawItem{URL: "https://github.com/elsewhere/renamed", MetadataJSON: `{"repository_id":2222}`}
	obsidian := &store.RawItem{URL: "https://github.com/obsidianmd/obsidian-skills", MetadataJSON: `{"repository_id":1126947080}`}
	got := dedupRawItemsBySent([]*store.RawItem{replacement, obsidian}, sent, prepareSentGitHubRepos(sent))
	if !slices.Equal(got, []*store.RawItem{replacement}) {
		t.Fatalf("known Obsidian transfer must be blocked, but unverified legacy IDs must not suppress recommendations: %v", got)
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
