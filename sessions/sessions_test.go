package sessions

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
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

// fixtureConfig lays out a config dir and returns it and its projects root.
// Registered under this test's pid are live-1 (unnamed, with a cwd), live-2
// (named, without a cwd) and live-3 (with no transcript); transcripts exist for
// live-1, live-2 and the exited gone-1. The registry also holds a duplicate of
// live-1, an entry for a dead pid, and files that are not session entries.
func fixtureConfig(t *testing.T) (cfg, root string) {
	t.Helper()
	cfg = t.TempDir()
	root = filepath.Join(cfg, "projects")
	reg := filepath.Join(cfg, "sessions")
	pid := strconv.Itoa(os.Getpid())
	live1 := `{"sessionId":"live-1","status":"busy","cwd":"/reg/cwd","pid":` + pid + `}`
	writeFile(t, filepath.Join(reg, "1.json"), live1)
	writeFile(t, filepath.Join(reg, "2.json"), live1)
	writeFile(t, filepath.Join(reg, "3.json"), `{"sessionId":"dead-1","status":"idle","pid":0}`)
	writeFile(t, filepath.Join(reg, "4.json"), `{"status":"idle","pid":`+pid+`}`)
	writeFile(t, filepath.Join(reg, "5.json"), `not json`)
	writeFile(t, filepath.Join(reg, "notes.txt"), live1)
	writeFile(t, filepath.Join(reg, "6.json"), `{"sessionId":"live-2","name":"reg-name","status":"idle","pid":`+pid+`}`)
	writeFile(t, filepath.Join(reg, "7.json"), `{"sessionId":"live-3","status":"waiting","cwd":"/reg/three","pid":`+pid+`}`)
	for _, id := range []string{"live-1", "live-2", "gone-1"} {
		writeFile(t, filepath.Join(root, "-work-proj", id+".jsonl"), fixtureTranscript)
	}
	return cfg, root
}

func TestLive(t *testing.T) {
	cfg, root := fixtureConfig(t)
	got, err := Live([]string{root, root})
	if err != nil {
		t.Fatalf("Live error = %v", err)
	}
	sort.Slice(got, func(i, j int) bool { return got[i].ID < got[j].ID })
	pid := os.Getpid()
	want := []Session{
		{ID: "live-1", Status: "busy", Cwd: "/reg/cwd", ConfigDir: cfg, PID: pid, Alive: true},
		{ID: "live-2", Name: "reg-name", Status: "idle", ConfigDir: cfg, PID: pid, Alive: true},
		{ID: "live-3", Status: "waiting", Cwd: "/reg/three", ConfigDir: cfg, PID: pid, Alive: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Live = %+v, want %+v", got, want)
	}
}

func TestList(t *testing.T) {
	cfg, root := fixtureConfig(t)
	pid := os.Getpid()

	got, err := List([]string{root}, true)
	if err != nil {
		t.Fatalf("List(exited) error = %v", err)
	}
	sort.Slice(got, func(i, j int) bool { return got[i].ID < got[j].ID })
	want := []Entry{
		{ // exited: name and cwd come from the transcript
			Session: Session{ID: "gone-1", Name: "fixer", Cwd: "/work/proj", ConfigDir: cfg},
			PRs:     fixturePRs,
		},
		{ // live: the transcript fills the name the registry lacks
			Session: Session{ID: "live-1", Name: "fixer", Status: "busy", Cwd: "/reg/cwd",
				ConfigDir: cfg, PID: pid, Alive: true},
			PRs: fixturePRs,
		},
		{ // live: the transcript fills the cwd the registry lacks
			Session: Session{ID: "live-2", Name: "reg-name", Status: "idle", Cwd: "/work/proj",
				ConfigDir: cfg, PID: pid, Alive: true},
			PRs: fixturePRs,
		},
		{ // live without a transcript: registry metadata only, no PRs
			Session: Session{ID: "live-3", Status: "waiting", Cwd: "/reg/three",
				ConfigDir: cfg, PID: pid, Alive: true},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("List(exited) = %+v, want %+v", got, want)
	}

	got, err = List([]string{root}, false)
	if err != nil {
		t.Fatalf("List(live only) error = %v", err)
	}
	var ids []string
	for _, e := range got {
		ids = append(ids, e.ID)
	}
	sort.Strings(ids)
	if want := []string{"live-1", "live-2", "live-3"}; !reflect.DeepEqual(ids, want) {
		t.Errorf("List(live only) IDs = %v, want %v", ids, want)
	}
}

func TestListConfigDirContainingProjects(t *testing.T) {
	// The config dir's own path has a "projects" segment, as with
	// CLAUDE_CONFIG_DIR=/home/u/projects/claude; ConfigDir must still be that
	// dir, not the path cut at its first "/projects/".
	cfg := filepath.Join(t.TempDir(), "projects", "claude")
	root := filepath.Join(cfg, "projects")
	writeFile(t, filepath.Join(cfg, "sessions", "1.json"),
		`{"sessionId":"live-1","status":"busy","pid":`+strconv.Itoa(os.Getpid())+`}`)
	writeFile(t, filepath.Join(root, "-work-proj", "live-1.jsonl"), fixtureTranscript)
	writeFile(t, filepath.Join(root, "-work-proj", "gone-1.jsonl"), fixtureTranscript)

	got, err := List([]string{root}, true)
	if err != nil {
		t.Fatalf("List error = %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("List = %+v, want live-1 and gone-1", got)
	}
	for _, e := range got {
		if e.ConfigDir != cfg {
			t.Errorf("%s ConfigDir = %q, want %q", e.ID, e.ConfigDir, cfg)
		}
	}
}

func TestListErrors(t *testing.T) {
	// A config with no sessions/ registry has no live sessions; that is not an error.
	root := filepath.Join(t.TempDir(), "projects")
	writeFile(t, filepath.Join(root, "-p", "gone-1.jsonl"), fixtureTranscript)
	if got, err := List([]string{root}, true); err != nil || len(got) != 1 {
		t.Errorf("List without a registry = (%d entries, %v), want (1, nil)", len(got), err)
	}

	// A registry that cannot be read is reported, with what could be read.
	cfg := t.TempDir()
	root = filepath.Join(cfg, "projects")
	writeFile(t, filepath.Join(cfg, "sessions"), "a file, not a dir")
	writeFile(t, filepath.Join(root, "-p", "gone-1.jsonl"), fixtureTranscript)
	if _, err := Live([]string{root}); err == nil {
		t.Error("Live with an unreadable registry: error = nil, want one")
	}
	if got, err := List([]string{root}, true); err == nil || len(got) != 1 {
		t.Errorf("List with an unreadable registry = (%d entries, %v), want (1, an error)", len(got), err)
	}

	// So is a projects subdir that cannot be read; root ignores permissions.
	if os.Geteuid() == 0 {
		return
	}
	locked := filepath.Join(root, "-locked")
	if err := os.Mkdir(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	if _, err := List([]string{root}, true); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("List with an unreadable projects subdir: error = %v, want fs.ErrPermission", err)
	}
}

func TestRoots(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", cfg)
	if got := Roots(); len(got) != 0 {
		t.Errorf("Roots() without a projects dir = %v, want none", got)
	}
	root := filepath.Join(cfg, "projects")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := Roots(); len(got) != 1 || got[0] != root {
		t.Errorf("Roots() = %v, want [%s]", got, root)
	}
}

func TestParseURL(t *testing.T) {
	type want struct {
		repo   string
		num    int
		ok     bool
		gitlab bool
	}
	cases := map[string]want{
		"https://github.com/rook/rook/pull/17801":                                {"rook/rook", 17801, true, false},
		"  https://github.com/o/r/pull/5/files  ":                                {"o/r", 5, true, false},
		"https://gitlab.example.com/group/subgroup/project/-/merge_requests/437": {"group/subgroup/project", 437, true, true},
		"https://github.com/o/r/pull/0":                                          {"", 0, false, false},
		"https://gl.example.com/o/r/-/merge_requests/0":                          {"", 0, false, false},
		"https://gitlab.com/o/r/pull/5":                                          {"", 0, false, false},
		"https://github.example.com/o/r/pull/5":                                  {"", 0, false, false},
		"1234":                                                                   {"", 0, false, false},
		"#1234":                                                                  {"", 0, false, false},
	}
	for in, w := range cases {
		ref, ok := ParseURL(in)
		if ref.Repo != w.repo || ref.Number != w.num || ok != w.ok || ref.IsGitLab() != w.gitlab {
			t.Errorf("ParseURL(%q) = (%+v, %v), want repo %q, number %d, ok %v, IsGitLab %v",
				in, ref, ok, w.repo, w.num, w.ok, w.gitlab)
		}
		wantURL := ""
		if w.ok {
			wantURL = strings.TrimSpace(in)
		}
		if ref.URL != wantURL {
			t.Errorf("ParseURL(%q).URL = %q, want %q", in, ref.URL, wantURL)
		}
	}
}
