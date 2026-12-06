package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"
	"time"
)

// ── Live GitHub activity ──────────────────────────────────────────────────────
// A background loop fetches the most recently pushed public repos once an hour
// from the unauthenticated GitHub API (60 req/h is plenty) and keeps them in
// memory. Readers never block on the network: they get the last good snapshot,
// or nothing before the first fetch lands. Set GITHUB_LIVE=0 to disable.

type repoActivity struct {
	name, desc string
	pushed     time.Time
}

var (
	ghMu     sync.RWMutex
	ghRecent []repoActivity
)

const ghRefresh = time.Hour

// startGitHubActivity launches the refresh loop; it stops with ctx.
func startGitHubActivity(ctx context.Context) {
	if os.Getenv("GITHUB_LIVE") == "0" {
		return
	}
	go func() {
		for {
			if repos, err := fetchRecentRepos(ctx); err == nil {
				ghMu.Lock()
				ghRecent = repos
				ghMu.Unlock()
			} else {
				fmt.Println("github activity:", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(ghRefresh):
			}
		}
	}()
}

func fetchRecentRepos(ctx context.Context) ([]repoActivity, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	url := "https://api.github.com/users/" + githubUser + "/repos?sort=pushed&per_page=12"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "shh-its-ssh")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %s", resp.Status)
	}
	var raw []ghRepo
	// The payload for 12 repos is ~60 KB; cap reads so a bad response can't
	// balloon memory.
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&raw); err != nil {
		return nil, err
	}
	return parseRepos(raw), nil
}

// ghRepo is the subset of the GitHub repo payload we use.
type ghRepo struct {
	Name     string    `json:"name"`
	Desc     string    `json:"description"`
	Fork     bool      `json:"fork"`
	PushedAt time.Time `json:"pushed_at"`
}

// parseRepos keeps original work only (no forks, not the profile README repo).
func parseRepos(raw []ghRepo) []repoActivity {
	var out []repoActivity
	for _, r := range raw {
		if r.Fork || r.Name == githubUser {
			continue
		}
		out = append(out, repoActivity{name: r.Name, desc: r.Desc, pushed: r.PushedAt})
		if len(out) == 5 {
			break
		}
	}
	return out
}

// recentActivity returns the last good snapshot (possibly empty).
func recentActivity() []repoActivity {
	ghMu.RLock()
	defer ghMu.RUnlock()
	return append([]repoActivity(nil), ghRecent...)
}

// recentRepos returns up to four recently pushed repo names.
func recentRepos() []string {
	var names []string
	for _, r := range recentActivity() {
		if len(names) == 4 {
			break
		}
		names = append(names, r.name)
	}
	return names
}

// ago renders a coarse relative time ("3h ago", "2d ago").
func ago(t time.Time, now time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Hour:
		return "just now"
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 60*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	default:
		return t.Format("Jan 2006")
	}
}
