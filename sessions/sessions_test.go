package sessions

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestCandidateProjectDirs(t *testing.T) {
	// CLAUDE_CONFIG_DIR set => authoritative, only its projects dir.
	got := candidateProjectDirs("/cfg/enterprise", "/home/me")
	if len(got) != 1 || got[0] != "/cfg/enterprise/projects" {
		t.Errorf("cfg set: got %v, want [/cfg/enterprise/projects]", got)
	}
	// Unset => Claude Code's documented default, ~/.claude only.
	got = candidateProjectDirs("", "/home/me")
	if len(got) != 1 || got[0] != "/home/me/.claude/projects" {
		t.Errorf("cfg unset: got %v, want [/home/me/.claude/projects]", got)
	}
	// Neither set => nothing (no home => no default).
	if got := candidateProjectDirs("", ""); got != nil {
		t.Errorf("no cfg, no home: got %v, want nil", got)
	}
}

func TestScanTrackedPreservesURL(t *testing.T) {
	mrURL := "https://gitlab.example.com/group/subgroup/project/-/merge_requests/437"
	data := []byte(`{"type":"pr-link","prNumber":437,"prRepository":"group/subgroup/project","prUrl":"` + mrURL + `"}`)
	refs := scanTracked(data)
	if len(refs) != 1 {
		t.Fatalf("got %d refs, want 1", len(refs))
	}
	r := refs[0]
	if r.Repo != "group/subgroup/project" || r.Number != 437 {
		t.Errorf("repo/num = %q/%d, want group/subgroup/project/437", r.Repo, r.Number)
	}
	if r.URL != mrURL {
		t.Errorf("url = %q, want %q", r.URL, mrURL)
	}
	if got := r.WebURL(); got != mrURL {
		t.Errorf("WebURL() = %q, want the stored MR URL", got)
	}
}

func TestParseMRURL(t *testing.T) {
	host, project, iid, ok := ParseMRURL("https://gl.example.com/group/sub/proj/-/merge_requests/42")
	if !ok || host != "gl.example.com" || project != "group/sub/proj" || iid != 42 {
		t.Errorf("ParseMRURL nested = (%q,%q,%d,%v), want (gl.example.com, group/sub/proj, 42, true)", host, project, iid, ok)
	}
	// trailing /diffs and query are tolerated
	if _, _, iid, ok := ParseMRURL("https://h/o/r/-/merge_requests/7/diffs?x=1"); !ok || iid != 7 {
		t.Errorf("ParseMRURL trailing = (%d,%v), want (7,true)", iid, ok)
	}
	for _, bad := range []string{
		"https://github.com/o/r/pull/5",    // GitHub PR, not MR
		"https://h/o/r/-/merge_requests/0", // iid must be positive
		"https://h/o/r/-/issues/5",         // not an MR path
		"not a url",
	} {
		if _, _, _, ok := ParseMRURL(bad); ok {
			t.Errorf("ParseMRURL(%q) ok=true, want false", bad)
		}
	}
}

func TestPRRefProvider(t *testing.T) {
	mr := PRRef{Repo: "grp/sub/proj", Number: 5, URL: "https://gl.example.com/grp/sub/proj/-/merge_requests/5"}
	if !mr.IsGitLab() || mr.Sigil() != "!" || mr.DisplayRef() != "grp/sub/proj!5" {
		t.Errorf("GitLab ref: IsGitLab=%v Sigil=%q DisplayRef=%q", mr.IsGitLab(), mr.Sigil(), mr.DisplayRef())
	}
	pr := PRRef{Repo: "o/r", Number: 9, URL: "https://github.com/o/r/pull/9"}
	if pr.IsGitLab() || pr.Sigil() != "#" || pr.DisplayRef() != "o/r#9" {
		t.Errorf("GitHub ref: IsGitLab=%v Sigil=%q DisplayRef=%q", pr.IsGitLab(), pr.Sigil(), pr.DisplayRef())
	}
}

func TestPRWebURL(t *testing.T) {
	// A stored URL (GitLab MR) is used verbatim.
	mr := PRRef{Repo: "grp/sub/proj", Number: 5, URL: "https://gl.example.com/grp/sub/proj/-/merge_requests/5"}
	if got := mr.WebURL(); got != mr.URL {
		t.Errorf("WebURL() = %q, want stored %q", got, mr.URL)
	}
	// No stored URL => github.com fallback reconstruction.
	legacy := PRRef{Repo: "o/r", Number: 9}
	if got, want := legacy.WebURL(), "https://github.com/o/r/pull/9"; got != want {
		t.Errorf("WebURL() fallback = %q, want %q", got, want)
	}
}

func TestPidAlive(t *testing.T) {
	if !pidAlive(os.Getpid()) {
		t.Error("pidAlive(self) = false, want true")
	}
	for _, pid := range []int{0, -1} {
		if pidAlive(pid) {
			t.Errorf("pidAlive(%d) = true, want false", pid)
		}
	}
}

func TestCfgFromPath(t *testing.T) {
	cases := map[string]string{
		"/home/me/.claude-personal/projects/-proj/uuid.jsonl": "/home/me/.claude-personal",
		"/home/me/.claude/projects/-p/x.jsonl":                "/home/me/.claude",
		"no-projects-marker":                                  "",
	}
	for in, want := range cases {
		if got := cfgFromPath(in); got != want {
			t.Errorf("cfgFromPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCwdFromTranscript(t *testing.T) {
	data := []byte(`{"type":"summary"}
{"type":"user","cwd":"/home/me/proj","message":{}}
`)
	if got := cwdFromTranscript(data); got != "/home/me/proj" {
		t.Errorf("cwdFromTranscript = %q, want /home/me/proj", got)
	}
	if got := cwdFromTranscript([]byte(`{"type":"x"}`)); got != "" {
		t.Errorf("cwdFromTranscript(none) = %q, want empty", got)
	}
}

func TestLatestCustomTitle(t *testing.T) {
	data := []byte(`{"type":"custom-title","customTitle":"first"}
{"type":"other"}
{"type":"custom-title","customTitle":"second"}
`)
	if got := latestCustomTitle(data); got != "second" {
		t.Errorf("latestCustomTitle = %q, want second", got)
	}
	if got := latestCustomTitle([]byte(`{"type":"x"}`)); got != "" {
		t.Errorf("latestCustomTitle(none) = %q, want empty", got)
	}
}

func TestReCreateCommandPosition(t *testing.T) {
	match := []string{
		"gh pr create --repo x",
		"cd /tmp\ngh pr create --draft",
		"foo && gh pr create",
		"BODY=$(mktemp); gh pr create",
	}
	noMatch := []string{
		"echo gh pr create",
		`echo "calls gh pr create here"`,
		"gh pr edit 1",
		"gh pr created",
	}
	for _, s := range match {
		if !reCreate.MatchString(s) {
			t.Errorf("reCreate should match %q", s)
		}
	}
	for _, s := range noMatch {
		if reCreate.MatchString(s) {
			t.Errorf("reCreate should NOT match %q", s)
		}
	}
}

// writeFile creates path, and any missing parent dirs, holding data.
func writeFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

// fixtureTranscript is a session that was renamed, tracks o/r#7, and created
// o/r#9 with gh pr create.
const fixtureTranscript = `{"type":"custom-title","customTitle":"fixer"}
{"type":"user","cwd":"/work/proj","message":{"content":"hi"}}
{"type":"pr-link","prNumber":7,"prRepository":"o/r","prUrl":"https://github.com/o/r/pull/7"}
{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","id":"tu1","input":{"command":"gh pr create --fill"}}]}}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"tu1","content":"https://github.com/o/r/pull/9\n"}]}}
`

var fixturePRs = []PRRef{
	{Repo: "o/r", Number: 7, URL: "https://github.com/o/r/pull/7"},
	{Repo: "o/r", Number: 9, Created: true, URL: "https://github.com/o/r/pull/9"},
}

func TestTracked(t *testing.T) {
	root := filepath.Join(t.TempDir(), "projects")
	writeFile(t, filepath.Join(root, "-work-proj", "sid-1.jsonl"), fixtureTranscript)
	// A subagent transcript is not the session's own.
	writeFile(t, filepath.Join(root, "-work-proj", "sid-1", "subagents", "sid-2.jsonl"), fixtureTranscript)

	got, err := Tracked([]string{root}, "sid-1")
	if err != nil {
		t.Fatalf("Tracked(sid-1) error = %v", err)
	}
	if !reflect.DeepEqual(got, fixturePRs) {
		t.Errorf("Tracked(sid-1) = %+v, want %+v", got, fixturePRs)
	}

	for _, id := range []string{"sid-2", "missing"} {
		if _, err := Tracked([]string{root}, id); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Tracked(%s) error = %v, want fs.ErrNotExist", id, err)
		}
	}
}
