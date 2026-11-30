package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"briefing-v3/internal/store"
)

const sentGitHubReposPath = "data/sent_github_repos.json"

// A URL can be reused by a different repository; retain every published ID.
type sentGitHubRepos map[string][]int64

var githubRepoPath = regexp.MustCompile(`^[a-z0-9-]+/[a-z0-9_.-]+$`)

func githubRepoSlug(rawURL string) string {
	u, err := url.Parse(normalizeSentURL(rawURL))
	if err != nil || u.Host != "github.com" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	slug := strings.Trim(u.Path, "/")
	if githubRepoPath.MatchString(slug) && !strings.HasSuffix(slug, "/.") && !strings.HasSuffix(slug, "/..") {
		return slug
	}
	return ""
}

func repoCandidateKey(it *store.RawItem) string {
	if slug := githubRepoSlug(it.URL); slug != "" {
		if id := it.RepoSignals().ID; id > 0 {
			return fmt.Sprintf("github-repo:%d", id)
		}
		return slug
	}
	return normalizeSentURL(it.URL)
}

func keepSelectedOpenSourceDrafts(items []*store.IssueItem, selected []*store.RawItem) []*store.IssueItem {
	allowed := make(map[string]string)
	for _, it := range selected {
		if it != nil && it.URL != "" {
			allowed[normalizeSentURL(it.URL)] = repoCandidateKey(it)
		}
	}
	published := make(map[string]bool)
	return slices.DeleteFunc(items, func(it *store.IssueItem) bool {
		if it == nil || it.Section != store.SectionOpenSource {
			return false
		}
		var keys []string
		for _, link := range publishedURLRE.FindAllString(it.BodyMD, -1) {
			key := allowed[normalizeSentURL(link)]
			if key == "" {
				if githubRepoSlug(link) != "" {
					return true
				}
				continue
			}
			if published[key] {
				return true
			}
			keys = append(keys, key)
		}
		for _, key := range keys {
			published[key] = true
		}
		return len(keys) == 0
	})
}

func loadSentGitHubRepos() sentGitHubRepos {
	data, err := os.ReadFile(sentGitHubReposPath)
	if err == nil {
		var known sentGitHubRepos
		if err := json.Unmarshal(data, &known); err == nil && known != nil {
			return known
		}
		fmt.Println("[WARN] dedup: invalid GitHub repository history; rebuilding from URLs")
	} else if !os.IsNotExist(err) {
		fmt.Printf("[WARN] dedup: read GitHub repository history: %v\n", err)
	}
	return make(sentGitHubRepos)
}

func saveSentGitHubRepos(known sentGitHubRepos) error {
	if err := os.MkdirAll(filepath.Dir(sentGitHubReposPath), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(sentGitHubReposPath), "sent-github-repos-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(known)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), sentGitHubReposPath)
}

func prepareSentGitHubRepos(ctx context.Context, sent map[string]bool, items []*store.RawItem) sentGitHubRepos {
	known := loadSentGitHubRepos()
	freshNames := make(map[string]bool)
	for _, it := range items {
		if it != nil && it.RepoSignals().ID > 0 {
			_, name, _ := strings.Cut(githubRepoSlug(it.URL), "/")
			if name != "" {
				freshNames[name] = true
			}
		}
	}
	if len(freshNames) == 0 {
		return known
	}
	seen := make(map[string]bool)
	var first, rest []string
	for link := range sent {
		slug := githubRepoSlug(link)
		if slug == "" || len(known[slug]) > 0 || seen[slug] {
			continue
		}
		seen[slug] = true
		_, name, _ := strings.Cut(slug, "/")
		if freshNames[name] {
			first = append(first, slug)
		} else {
			rest = append(rest, slug)
		}
	}
	slices.Sort(first)
	slices.Sort(rest)
	pending := append(first, rest...)
	if len(pending) == 0 {
		return known
	}
	token := strings.TrimSpace(os.Getenv("BRIEFING_GITHUB_TOKEN"))
	lookupSentGitHubRepos(ctx, known, pending, token)
	return known
}

func lookupSentGitHubRepos(ctx context.Context, known sentGitHubRepos, pending []string, token string) {
	client := &http.Client{Timeout: 6 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 || req.URL.Scheme != "https" || req.URL.Host != "api.github.com" {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	ctx, cancel := context.WithTimeout(ctx, 75*time.Second)
	defer cancel()
	before := len(known)
	// shortcut: unauthenticated lookup is bounded to 30 requests per run; set BRIEFING_GITHUB_TOKEN for bulk archive migration.
	if token == "" && len(pending) > 30 {
		pending = pending[:30]
	}
	var workers sync.WaitGroup
	var mu sync.Mutex
	next := 0
	for range min(4, len(pending)) {
		workers.Go(func() {
			for ctx.Err() == nil {
				mu.Lock()
				if next == len(pending) {
					mu.Unlock()
					return
				}
				slug := pending[next]
				next++
				mu.Unlock()
				id, stop := fetchGitHubRepoID(ctx, client, slug, token)
				if stop {
					cancel()
				}
				if id > 0 {
					mu.Lock()
					known[slug] = append(known[slug], id)
					mu.Unlock()
				}
			}
		})
	}
	workers.Wait()
	if added := len(known) - before; added > 0 {
		fmt.Printf("[dedup] backfilled %d GitHub repository IDs from %d historical URLs\n", added, len(pending))
		if err := saveSentGitHubRepos(known); err != nil {
			fmt.Printf("[WARN] dedup: save GitHub repository history: %v\n", err)
		}
	}
	if ctx.Err() != nil {
		fmt.Println("[WARN] dedup: GitHub repository history lookup stopped early; unresolved URLs will be retried")
	}
}

func fetchGitHubRepoID(ctx context.Context, client *http.Client, slug, token string) (id int64, stop bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/"+slug, nil)
	if err != nil {
		return 0, false
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "briefing-ingest")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, false
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusForbidden, http.StatusTooManyRequests, http.StatusUnauthorized:
		return 0, true
	case http.StatusOK:
		var repo struct{ ID int64 }
		if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&repo) == nil {
			return repo.ID, false
		}
	}
	return 0, false
}

func recordSentGitHubRepos(known sentGitHubRepos, urls []string, items []*store.RawItem) {
	sent := make(map[string]bool)
	for _, raw := range urls {
		if slug := githubRepoSlug(raw); slug != "" {
			sent[slug] = true
		}
	}
	changed := false
	for _, it := range items {
		if it == nil {
			continue
		}
		slug := githubRepoSlug(it.URL)
		if sent[slug] {
			if id := it.RepoSignals().ID; id > 0 && !slices.Contains(known[slug], id) {
				known[slug] = append(known[slug], id)
				changed = true
			}
		}
	}
	if changed {
		if err := saveSentGitHubRepos(known); err != nil {
			fmt.Printf("[WARN] dedup: save GitHub repository history: %v\n", err)
		}
	}
}
