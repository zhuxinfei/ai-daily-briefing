package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"briefing-v3/internal/config"
	"briefing-v3/internal/store"
)

func TestDailyRunSkipsExistingSiteReportBeforeIngest(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("BRIEFING_SKIP_IF_REPORT_EXISTS", "1")
	t.Setenv("GITHUB_ACTIONS", "true")
	t.Setenv("HEXTRA_SITE_DIR", t.TempDir())
	t.Setenv("BRIEFING_REPORT_URL_BASE", "")
	date := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	path := filepath.Join(os.Getenv("HEXTRA_SITE_DIR"), "content/cn/2026/2026-12/2026-12-01.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("already published"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir("data", 0o700); err != nil {
		t.Fatal(err)
	}
	// No domain or feed is seeded; a run that starts writing a draft or ingesting will fail.
	if err := runPipeline(t.Context(), &config.Config{}, date, &globalFlags{domain: "ai"}); err != nil {
		t.Fatalf("already published report should be a no-op: %v", err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "already published" {
		t.Fatalf("published report changed: %q, %v", got, err)
	}
}

func TestRetentionCompactsPagesFromAnEarlierPrune(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "state.db")
	s, err := store.New(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertDomain(ctx, &store.Domain{ID: "ai"}); err != nil {
		t.Fatal(err)
	}
	sourceID, err := s.UpsertSource(ctx, &store.Source{DomainID: "ai", Type: "rss", Name: "retention", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().UTC().AddDate(0, 0, -40)
	if err := s.InsertRawItems(ctx, []*store.RawItem{{DomainID: "ai", SourceID: sourceID, ExternalID: "old", URL: "https://example.test/old", FetchedAt: old, Content: strings.Repeat("x", 256<<10)}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Compact(ctx); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := s.PruneRawItems(ctx, time.Now().UTC().AddDate(0, 0, -30)); err != nil || n != 1 {
		t.Fatalf("first prune: %d, %v", n, err)
	}
	pruneRawItemsForRetention(ctx, s, &config.Config{Retention: config.RetentionConfig{RawItemsDays: 30}}, func(msg string) { t.Log(msg) })
	after, err := os.Stat(path)
	if err != nil || after.Size() >= before.Size() {
		t.Fatalf("rerun did not shrink the database: %v, %v", after, err)
	}
}
