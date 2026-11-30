package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"briefing-v3/internal/store"
)

const sentGitHubReposPath = "data/sent_github_repos.json"

// A URL can be reused by a different repository; retain every published ID.
type sentGitHubRepos map[string][]int64

type publishedRepoLedger struct {
	Published sentGitHubRepos `json:"published"`
}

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
		var ledger publishedRepoLedger
		if err := json.Unmarshal(data, &ledger); err == nil && ledger.Published != nil {
			return ledger.Published
		}
		fmt.Println("[WARN] dedup: ignoring unverified GitHub repository history; using published URLs")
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
	err = json.NewEncoder(f).Encode(publishedRepoLedger{Published: known})
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), sentGitHubReposPath)
}

func prepareSentGitHubRepos(sent map[string]bool) sentGitHubRepos {
	known := loadSentGitHubRepos()
	// Manually reconciled against the 2026-04-16 published article and GitHub's
	// verified transfer to obsidianmd/obsidian-skills. Never infer historical
	// identities from whichever repository occupies a URL today.
	const oldObsidian = "kepano/obsidian-skills"
	if sent["https://github.com/"+oldObsidian] && !slices.Contains(known[oldObsidian], 1126947080) {
		known[oldObsidian] = append(known[oldObsidian], 1126947080)
	}
	return known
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
