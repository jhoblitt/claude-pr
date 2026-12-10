package sessions

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// PRRef is a pull request (GitHub) or merge request (GitLab) a session
// references.
type PRRef struct {
	Repo   string // "owner/repo" for GitHub; the full, possibly nested, project path for GitLab
	Number int    // PR number or MR iid
	// Created reports that the session created it: one of its `gh pr create`
	// calls printed the PR's URL. Only GitHub PRs are ever flagged.
	Created bool
	// URL is the web URL Claude Code recorded; "" for refs that predate
	// recorded URLs. Use WebURL for a link that is never empty.
	URL string
}

// WebURL is the PR/MR web address: the URL Claude Code recorded (which for a
// GitLab MR is the correct /-/merge_requests/ link on its host), falling back to
// a github.com/<repo>/pull/<n> reconstruction only when none was stored.
func (p PRRef) WebURL() string {
	if p.URL != "" {
		return p.URL
	}
	return fmt.Sprintf("https://github.com/%s/pull/%d", p.Repo, p.Number)
}

// IsGitLab reports whether a ref is a GitLab merge request, decided from the
// recorded URL (GitLab MR URLs carry the "/-/merge_requests/" path).
func (p PRRef) IsGitLab() bool {
	return strings.Contains(p.URL, "/-/merge_requests/")
}

// Sigil is the provider's reference marker: "!" for a GitLab MR, "#" otherwise.
func (p PRRef) Sigil() string {
	if p.IsGitLab() {
		return "!"
	}
	return "#"
}

// DisplayRef is the fully-qualified human reference, e.g. "rook/rook#17801" or
// "group/sub/project!437".
func (p PRRef) DisplayRef() string {
	return p.Repo + p.Sigil() + strconv.Itoa(p.Number)
}

// rePRURLArg parses a full GitHub PR URL, tolerating a trailing path, query or
// fragment.
var rePRURLArg = regexp.MustCompile(`^https?://github\.com/([^/\s]+/[^/\s]+)/pull/(\d+)(?:[/?#].*)?$`)

// reMRURL parses a GitLab merge request URL:
//
//	scheme://<host>/<project path>/-/merge_requests/<iid>
//
// The project path may contain nested group segments, so it is captured
// non-greedily up to the "/-/merge_requests/" delimiter.
var reMRURL = regexp.MustCompile(`^https?://([^/\s]+)/(\S+?)/-/merge_requests/(\d+)(?:[/?#].*)?$`)

// ParseURL parses a GitHub PR URL or a GitLab MR URL into a reference with
// Repo, Number and URL set; URL is the input with surrounding whitespace
// removed, so IsGitLab and WebURL are right for it. The GitHub form is
// github.com only, not GitHub Enterprise:
// http(s)://github.com/<owner>/<repo>/pull/<n>. The GitLab form is any host's
// http(s)://<host>/<project path>/-/merge_requests/<iid>. A trailing path,
// query or fragment is tolerated (".../pull/5/files"); the number must be
// positive.
func ParseURL(u string) (PRRef, bool) {
	u = strings.TrimSpace(u)
	if m := rePRURLArg.FindStringSubmatch(u); m != nil {
		if n, err := strconv.Atoi(m[2]); err == nil && n > 0 {
			return PRRef{Repo: m[1], Number: n, URL: u}, true
		}
		return PRRef{}, false
	}
	if _, project, iid, ok := ParseMRURL(u); ok {
		return PRRef{Repo: project, Number: iid, URL: u}, true
	}
	return PRRef{}, false
}

// ParseMRURL extracts (host, projectPath, iid) from a GitLab MR URL; the iid
// must be positive.
func ParseMRURL(u string) (host, project string, iid int, ok bool) {
	m := reMRURL.FindStringSubmatch(strings.TrimSpace(u))
	if m == nil {
		return "", "", 0, false
	}
	n, err := strconv.Atoi(m[3])
	if err != nil || n <= 0 {
		return "", "", 0, false
	}
	return m[1], m[2], n, true
}
