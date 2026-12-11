package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"briefing-v3/internal/config"
	"briefing-v3/internal/gate"
	"briefing-v3/internal/publish"
	"briefing-v3/internal/store"
)

func TestBuildFallbackHeaderCardKeepsCompleteTitles(t *testing.T) {
	main := strings.Repeat("完整主标题，不能按标点切分。", 5)
	sub := strings.Repeat("English. Sidebar, headline; still continues. ", 3)
	long := strings.Repeat("LongUnbrokenStoryTitle", 12)
	items := []*store.IssueItem{
		{Section: "product_update", Title: long + "1"},
		{Section: "product_update", Title: "a"},
		{Section: "product_update", Title: "b"},
		{Section: "product_update", Title: "c"},
		{Section: "research", Title: "d"},
		{Section: "research", Title: "e"},
		{Section: "research", Title: long + "2", BodyMD: "Description."},
		{Section: "industry", Title: "f", BodyMD: "Description."},
	}
	h := buildFallbackHeaderCard(items, "- "+main+"\n"+sub+"\n"+long, 1, "2026-12-10")
	if h.MainHeadline != main || h.SubHeadline != strings.TrimSpace(sub)+"\n"+long {
		t.Fatalf("fallback lost main or sidebar title text: %+v", h)
	}
	if h.TopStories[0].Title != long+"1" || h.TopStories[6].Title != long+"2" || h.TopStories[7].Title != "f · Description." {
		t.Fatalf("fallback lost story title or short description: %+v", h.TopStories)
	}
}

func TestPipelineOpenSourceDiscoveryRespectsHistoryWithoutRankedItems(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("HEXTRA_SITE_DIR", "")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	composePrompt := make(chan string, 1)
	rankID := regexp.MustCompile(`\[id=(\d+)\] example/not-relevant`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/trending" {
			fmt.Fprint(w, `<article class="Box-row"><h2><a href="/example/not-relevant">repo</a></h2></article>`)
			return
		}
		if r.URL.Path == "/search" {
			pushed := time.Now().UTC().Format(time.RFC3339)
			fmt.Fprintf(w, `{"items":[{"full_name":"example/published","stargazers_count":300000,"pushed_at":%q},{"full_name":"example/Repeated","stargazers_count":200000,"pushed_at":%q},{"full_name":"example/fresh","stargazers_count":100000,"pushed_at":%q}]}`, pushed, pushed, pushed)
			return
		}
		body, _ := io.ReadAll(r.Body)
		if rankID.Match(body) {
			fmt.Fprint(w, `{"choices":[{"message":{"content":"[]"}}]}`)
			return
		}
		composePrompt <- string(body)
		cancel() // Stop at compose; the test does not publish or call external services.
	}))
	defer server.Close()

	if err := os.Mkdir("data", 0o700); err != nil {
		t.Fatal(err)
	}
	s, err := store.New("data/briefing.db")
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
	if _, err := s.UpsertSource(ctx, &store.Source{
		DomainID: "ai", Type: "github_trending", Name: "Trending", Enabled: true,
		ConfigJSON: fmt.Sprintf(`{"url":%q,"category":"project"}`, server.URL+"/trending"),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertSource(ctx, &store.Source{
		DomainID: "ai", Type: "github_search", Name: "GitHub Search", Enabled: true,
		ConfigJSON: fmt.Sprintf(`{"url":%q,"category":"project","topic":"ai-agents"}`, server.URL+"/search"),
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sentURLsPath, []byte("https://github.com/example/published\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sentTitlesPath, []byte("Repeated\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := &config.Config{
		Window:   config.WindowConfig{LookbackHours: 24},
		LLM:      config.LLMConfig{BaseURL: server.URL, APIKey: "test", Model: "test", MaxRetries: 1},
		Sections: []config.SectionConfig{{ID: store.SectionOpenSource, Title: "Open Source", MinItems: 3}},
	}
	runErr := runPipeline(ctx, cfg, time.Now().UTC(), &globalFlags{domain: "ai", target: "test", dryRun: true})
	select {
	case prompt := <-composePrompt:
		if got := regexp.MustCompile(`https://github\.com/example/[A-Za-z-]+`).FindAllString(prompt, -1); !slices.Equal(got, []string{"https://github.com/example/fresh"}) {
			t.Errorf("compose got %v, want only the unpublished discovery", got)
		}
	default:
		t.Fatalf("pipeline never reached compose: %v", runErr)
	}
}

func TestOpenSourceWeeklyLeadsWithDailyAndDiscoverySlots(t *testing.T) {
	weekly := &store.RawItem{ID: 1, URL: "https://github.com/example/weekly", MetadataJSON: `{"trending_period":"weekly","stars":300}`}
	secondWeek := &store.RawItem{ID: 2, URL: "https://github.com/example/weekly2", MetadataJSON: `{"trending_period":"weekly","stars":200}`}
	duplicate := &store.RawItem{ID: 3, URL: "https://github.com/Example/WEEKLY/", MetadataJSON: `{"trending_period":"daily","stars":1000}`}
	daily := &store.RawItem{ID: 4, URL: "https://github.com/example/daily", MetadataJSON: `{"trending_period":"daily","stars":500}`}
	secondDay := &store.RawItem{ID: 5, URL: "https://github.com/example/daily2", MetadataJSON: `{"trending_period":"daily","stars":400}`}
	discovery := &store.RawItem{ID: 6, SourceID: 2, URL: "https://github.com/example/discovery", MetadataJSON: `{"stars_total":200000}`}
	pool := []*store.RawItem{
		{ID: 7, SourceID: 2, URL: duplicate.URL, MetadataJSON: `{"stars_total":300000}`},
		{ID: 8, SourceID: 2, URL: "https://github.com/example/other", MetadataJSON: `{"stars_total":100000}`},
		{ID: 9, SourceID: 2, URL: "https://github.com/example/rejected-search", MetadataJSON: `{"repository_id":99,"stars_total":400000}`},
		{ID: 10, URL: "https://github.com/example/rejected-trending", MetadataJSON: `{"repository_id":99,"trending_period":"weekly"}`},
		discovery,
	}
	ranked := []*store.RawItem{duplicate, daily, secondDay, weekly, secondWeek}
	for _, tc := range []struct {
		limit int
		want  []*store.RawItem
	}{
		{1, []*store.RawItem{weekly}},
		{2, []*store.RawItem{weekly, discovery}},
		{3, []*store.RawItem{weekly, daily, discovery}},
		{6, []*store.RawItem{weekly, secondWeek, daily, discovery}},
	} {
		sectioned := map[string][]*store.RawItem{store.SectionOpenSource: ranked}
		selectOpenSource(sectioned, pool, tc.limit, map[int64]bool{2: true})
		if got := sectioned[store.SectionOpenSource]; !slices.Equal(got, tc.want) {
			t.Errorf("limit %d: got %v, want %v", tc.limit, got, tc.want)
		}
	}
}

func TestOpenSourceHistoryRecordsOnlyPublishedLinks(t *testing.T) {
	item := &store.IssueItem{
		Section:        store.SectionOpenSource,
		BodyMD:         "[查看仓库](https://github.com/example/published)",
		SourceURLsJSON: `["https://github.com/example/published","https://github.com/example/omitted"]`,
	}
	if got := collectIssueItemSourceURLs([]*store.IssueItem{item}); !slices.Equal(got, []string{"https://github.com/example/published"}) {
		t.Errorf("recorded URLs = %v, want only the repo shown in the report", got)
	}
}

// TestExtractDateFromURL 验证 T18: filter 多角度时效性 — URL 路径日期解析
// 覆盖 4 种主流格式 (TechCrunch/Substack/Simon Willison/arxiv).
func TestExtractDateFromURL(t *testing.T) {
	cases := []struct {
		name string
		url  string
		want time.Time
		ok   bool
	}{
		{
			name: "techcrunch_slash_format",
			url:  "https://techcrunch.com/2026/04/13/openai-bought-hiro/",
			want: time.Date(2026, 4, 13, 0, 0, 0, 0, time.UTC),
			ok:   true,
		},
		{
			name: "simonw_month_abbr",
			url:  "https://simonwillison.net/2026/Apr/14/cybersecurity/",
			want: time.Date(2026, 4, 14, 0, 0, 0, 0, time.UTC),
			ok:   true,
		},
		{
			name: "substack_dash",
			url:  "https://example.substack.com/p/2026-04-15-claude-update/",
			want: time.Date(2026, 4, 15, 0, 0, 0, 0, time.UTC),
			ok:   true,
		},
		{
			// 2026-04-16 修复: arxiv ID 不编码日号, 不再返回伪日期 (day=1
			// 会让 filter 误判当月中下旬论文为 "旧文" drop 掉). arxiv 的
			// RSS pubDate 本身可靠, 不走 URL sanity check.
			name: "arxiv_yymm_skipped",
			url:  "https://arxiv.org/abs/2604.11465",
			want: time.Time{},
			ok:   false,
		},
		{
			name: "arxiv_old_yymm_skipped",
			url:  "https://arxiv.org/abs/2401.99999",
			want: time.Time{},
			ok:   false,
		},
		{
			name: "no_date_in_url",
			url:  "https://github.com/google/magika",
			want: time.Time{},
			ok:   false,
		},
		{
			name: "invalid_month",
			url:  "https://x.com/2026/13/05/post/",
			want: time.Time{},
			ok:   false,
		},
		{
			name: "empty_url",
			url:  "",
			want: time.Time{},
			ok:   false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := extractDateFromURL(tc.url)
			if ok != tc.ok {
				t.Fatalf("ok=%v want=%v (url %q)", ok, tc.ok, tc.url)
			}
			if ok && !got.Equal(tc.want) {
				t.Errorf("got=%v want=%v", got, tc.want)
			}
		})
	}
}

// TestFilterByWindow_StrictPublishedAt 验证 T1: 零 PublishedAt 直接 drop,
// 不再用 FetchedAt 兜底.
func TestFilterByWindow_StrictPublishedAt(t *testing.T) {
	cutoff := time.Date(2026, 4, 14, 0, 0, 0, 0, time.UTC)
	items := []*store.RawItem{
		{ID: 1, Title: "fresh", URL: "https://x.com/fresh", PublishedAt: cutoff.Add(2 * time.Hour), FetchedAt: cutoff.Add(2 * time.Hour)},
		{ID: 2, Title: "stale", URL: "https://x.com/stale", PublishedAt: cutoff.Add(-25 * time.Hour), FetchedAt: cutoff.Add(2 * time.Hour)},
		{ID: 3, Title: "unknown_pub_with_fetch", URL: "https://x.com/unknown", PublishedAt: time.Time{}, FetchedAt: cutoff.Add(2 * time.Hour)},
	}
	out := filterByWindow(items, cutoff)
	if len(out) != 1 {
		t.Fatalf("expected 1 item passes (only 'fresh'), got %d: %v", len(out), out)
	}
	if out[0].Title != "fresh" {
		t.Errorf("expected 'fresh', got %q", out[0].Title)
	}
}

// TestFilterByWindow_URLDateSanityCheck 验证 T18: PublishedAt 看似新但 URL
// 路径日期老于 cutoff → drop (catches RSS 重发旧文).
func TestFilterByWindow_URLDateSanityCheck(t *testing.T) {
	cutoff := time.Date(2026, 4, 14, 0, 0, 0, 0, time.UTC)
	items := []*store.RawItem{
		{
			ID: 1, Title: "republished old article",
			URL:         "https://techcrunch.com/2024/12/05/old-news/",
			PublishedAt: cutoff.Add(2 * time.Hour),
			FetchedAt:   cutoff.Add(2 * time.Hour),
		},
		{
			ID: 2, Title: "real fresh article",
			URL:         "https://techcrunch.com/2026/04/14/new-news/",
			PublishedAt: cutoff.Add(2 * time.Hour),
			FetchedAt:   cutoff.Add(2 * time.Hour),
		},
	}
	out := filterByWindow(items, cutoff)
	if len(out) != 1 {
		t.Fatalf("URL date sanity should drop the 2024 article; got %d items: %v", len(out), out)
	}
	if out[0].Title != "real fresh article" {
		t.Errorf("expected 'real fresh article' to survive, got %q", out[0].Title)
	}
}

func TestGateFailureBlocksRun(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		target string
		report *gate.Report
		want   bool
	}{
		{
			name:   "auto_warn_is_non_fatal",
			target: "auto",
			report: &gate.Report{Pass: false, Warn: true, Warnings: []string{"section 覆盖不足"}},
			want:   false,
		},
		{
			name:   "prod_warn_is_non_fatal",
			target: "prod",
			report: &gate.Report{Pass: false, Warn: true, Warnings: []string{"section 覆盖不足"}},
			want:   false,
		},
		{
			name:   "auto_hard_fail_blocks",
			target: "auto",
			report: &gate.Report{Pass: false, Warn: false, Reasons: []string{"条目为零"}},
			want:   true,
		},
		{
			name:   "pass_never_blocks",
			target: "auto",
			report: &gate.Report{Pass: true},
			want:   false,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := gateFailureBlocksRun(tc.target, tc.report); got != tc.want {
				t.Fatalf("gateFailureBlocksRun(%q) = %v, want %v", tc.target, got, tc.want)
			}
		})
	}
}

func TestGateFailureDetail(t *testing.T) {
	t.Parallel()

	if got := gateFailureDetail(&gate.Report{Pass: false, Warn: true, Warnings: []string{"条目不足", "section 覆盖不足"}}); got != "条目不足; section 覆盖不足" {
		t.Fatalf("unexpected warn detail: %q", got)
	}
	if got := gateFailureDetail(&gate.Report{Pass: false, Warn: false, Reasons: []string{"条目为零"}}); got != "条目为零" {
		t.Fatalf("unexpected fail detail: %q", got)
	}
}

func TestShouldPostGateAlert(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		report *gate.Report
		want   bool
	}{
		{
			name:   "nil_report",
			report: nil,
			want:   false,
		},
		{
			name:   "pass",
			report: &gate.Report{Pass: true},
			want:   false,
		},
		{
			name:   "warn",
			report: &gate.Report{Pass: false, Warn: true},
			want:   true,
		},
		{
			name:   "hard_fail",
			report: &gate.Report{Pass: false, Warn: false},
			want:   true,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := shouldPostGateAlert(tc.report); got != tc.want {
				t.Fatalf("shouldPostGateAlert() = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestProdPublishIssues covers the prod-channel readiness gate in run.go. The
// gate blocks hard — any returned issue skips the prod channel and fails the
// run — so which checks exist is load-bearing, and the per-module table below
// names each one rather than counting them.
func TestProdPublishIssues(t *testing.T) {
	// Every case carries the same non-public report URL: checkPublicReportURL
	// is deliberately warn-only, so it must never contribute to the returned
	// issues, and keeping the bad link in the fixtures pins that.
	const nonPublicURL = "file:///tmp/report.html"

	t.Run("complete_modules_and_public_link", func(t *testing.T) {
		origProbe := urlProbe
		urlProbe = func(ctx context.Context, method, rawURL string) (int, error) {
			return 200, nil
		}
		defer func() { urlProbe = origProbe }()

		rendered := &publish.RenderedIssue{
			Issue: &store.Issue{Summary: "1. 今日摘要"},
			Insight: &store.IssueInsight{
				IndustryMD: "1. 行业洞察",
				OurMD:      "1. 给程序员的启发",
			},
			ReportURL: "https://briefing.example.com/2026/2026-04/2026-04-12/",
		}
		if issues := prodPublishIssues(context.Background(), rendered); len(issues) != 0 {
			t.Fatalf("prodPublishIssues() = %v, want empty", issues)
		}
	})

	t.Run("per_module", func(t *testing.T) {
		cases := []struct {
			name       string
			summary    string
			industryMD string
			ourMD      string
			want       []string
		}{
			{
				name:    "every module present",
				summary: "1. 今日摘要", industryMD: "1. 行业洞察", ourMD: "1. 给程序员的启发",
				want: nil,
			},
			{
				name:    "行业洞察 missing",
				summary: "1. 今日摘要", ourMD: "1. 给程序员的启发",
				want: []string{"缺少完整行业洞察"},
			},
			{
				name:    "给程序员的启发 missing",
				summary: "1. 今日摘要", industryMD: "1. 行业洞察",
				want: []string{"缺少完整给程序员的启发"},
			},
			{
				name:    "今日摘要 missing",
				summary: "", industryMD: "1. 行业洞察", ourMD: "1. 给程序员的启发",
				want: []string{"缺少完整今日摘要"},
			},
			{
				name: "every module missing",
				want: []string{"缺少完整行业洞察", "缺少完整给程序员的启发", "缺少完整今日摘要"},
			},
			{
				// The checks use strings.TrimSpace, so whitespace must read as
				// absent — a section of blank lines is not content.
				name:    "whitespace-only counts as missing",
				summary: "   ", industryMD: "\n\t ", ourMD: " ",
				want: []string{"缺少完整行业洞察", "缺少完整给程序员的启发", "缺少完整今日摘要"},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				rendered := &publish.RenderedIssue{
					Issue:     &store.Issue{Summary: tc.summary},
					Insight:   &store.IssueInsight{IndustryMD: tc.industryMD, OurMD: tc.ourMD},
					ReportURL: nonPublicURL,
				}
				got := prodPublishIssues(context.Background(), rendered)
				if !slices.Equal(got, tc.want) {
					t.Errorf("prodPublishIssues() = %v, want %v", got, tc.want)
				}
			})
		}
	})

	t.Run("nil receivers", func(t *testing.T) {
		// A nil insight is the "generation never ran" case: both insight
		// modules are missing, and the summary is still checked on its own.
		rendered := &publish.RenderedIssue{
			Issue:     &store.Issue{Summary: "1. 今日摘要"},
			Insight:   nil,
			ReportURL: nonPublicURL,
		}
		want := []string{"缺少完整行业洞察", "缺少完整给程序员的启发"}
		if got := prodPublishIssues(context.Background(), rendered); !slices.Equal(got, want) {
			t.Errorf("nil Insight: prodPublishIssues() = %v, want %v", got, want)
		}

		// No issue at all short-circuits to a single message.
		if got := prodPublishIssues(context.Background(), &publish.RenderedIssue{}); !slices.Equal(got, []string{"缺少日报对象"}) {
			t.Errorf("nil Issue: prodPublishIssues() = %v, want [缺少日报对象]", got)
		}
		if got := prodPublishIssues(context.Background(), nil); !slices.Equal(got, []string{"缺少日报对象"}) {
			t.Errorf("nil rendered: prodPublishIssues() = %v, want [缺少日报对象]", got)
		}
	})
}
