// Package sessions reads Claude Code's local session state, read-only: the
// daemon's registry of running sessions, and the JSONL transcripts from which
// it recovers exited sessions and the pull requests (GitHub) and merge
// requests (GitLab) each session references or created.
package sessions

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Session is one Claude Code session.
type Session struct {
	ID     string // session UUID, which `claude --resume` accepts
	Name   string // session name (its /rename title); "" when it has none
	Status string // registry status ("busy", "idle", "waiting", ...); "" for an exited session
	Cwd    string // working directory
	// ConfigDir is the Claude config dir the session belongs to, which
	// `claude --resume` needs as CLAUDE_CONFIG_DIR.
	ConfigDir string
	PID       int  // process ID from the registry; 0 for an exited session
	Alive     bool // the session's process is running
}

// regEntry is the on-disk form of a sessions/<pid>.json registry file.
type regEntry struct {
	SessionID string `json:"sessionId"`
	Name      string `json:"name"`
	Status    string `json:"status"`
	Cwd       string `json:"cwd"`
	Pid       int    `json:"pid"`
}

// Live returns the running sessions from each config's sessions/ registry (the
// daemon prunes the registry on exit, so this is live-only), de-duplicated by
// session ID, in no particular order. roots are projects dirs as returned by
// Roots; the registry is the sessions/ dir beside each, and a config without
// one has no live sessions. A registry dir that exists but cannot be read is
// reported in the error, joined with any others, alongside the sessions that
// could be read; an unreadable or malformed entry, or one whose process is
// gone, is skipped.
func Live(roots []string) ([]Session, error) {
	bySID := map[string]Session{}
	seenDir := map[string]bool{}
	var errs []error
	for _, root := range roots {
		cfgDir := filepath.Dir(root)
		dir := filepath.Join(cfgDir, "sessions")
		if seenDir[dir] {
			continue
		}
		seenDir[dir] = true
		entries, err := os.ReadDir(dir)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				errs = append(errs, err)
			}
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
				continue
			}
			data, err := os.ReadFile(filepath.Join(dir, e.Name()))
			if err != nil {
				continue
			}
			var r regEntry
			if json.Unmarshal(data, &r) != nil || r.SessionID == "" || !pidAlive(r.Pid) {
				continue
			}
			if _, ok := bySID[r.SessionID]; !ok {
				bySID[r.SessionID] = Session{
					ID:        r.SessionID,
					Name:      r.Name,
					Status:    r.Status,
					Cwd:       r.Cwd,
					ConfigDir: cfgDir,
					PID:       r.Pid,
					Alive:     true,
				}
			}
		}
	}
	out := make([]Session, 0, len(bySID))
	for _, s := range bySID {
		out = append(out, s)
	}
	return out, errors.Join(errs...)
}

// Entry is a session together with the PRs it tracks.
type Entry struct {
	Session
	PRs []PRRef // sorted by Repo, then Number; empty when there is no readable transcript
}

// List returns the live sessions (see Live) and, when includeExited is set,
// every other session that has a transcript under roots, as an exited
// session. It reads each session's transcript once: PRs is filled from it, an
// exited session takes its Name and Cwd from it, a live one fills only a Name
// or Cwd the registry lacked, and ConfigDir is the config dir holding the
// transcript, falling back to the registry's. Entries are in no particular
// order. As with Live, directories that exist but cannot be read are reported
// in the error alongside the entries that could be built; a transcript that
// cannot be read leaves its session without PRs.
func List(roots []string, includeExited bool) ([]Entry, error) {
	idx, idxErr := transcriptIndex(roots)
	ss, liveErr := Live(roots)
	if includeExited {
		liveSet := map[string]bool{}
		for _, s := range ss {
			liveSet[s.ID] = true
		}
		for uuid := range idx {
			if !liveSet[uuid] {
				ss = append(ss, Session{ID: uuid})
			}
		}
	}

	out := make([]Entry, 0, len(ss))
	for _, s := range ss {
		var prs []PRRef
		tf := idx[s.ID]
		if tf != "" {
			if data, err := os.ReadFile(tf); err == nil {
				prs = scanTracked(data)
				if !s.Alive { // exited: registry is gone, so pull metadata from the transcript
					s.Name, s.Cwd = latestCustomTitle(data), cwdFromTranscript(data)
				} else {
					if s.Name == "" { // registry entries can lack the /rename title
						s.Name = latestCustomTitle(data)
					}
					if s.Cwd == "" {
						s.Cwd = cwdFromTranscript(data)
					}
				}
			}
		}
		if cfg := cfgFromPath(tf); cfg != "" {
			s.ConfigDir = cfg
		}
		out = append(out, Entry{Session: s, PRs: prs})
	}
	return out, errors.Join(liveErr, idxErr)
}

// Tracked returns the PRs the session sessionID tracks, live or exited, as List
// reports them in Entry.PRs. Each call walks every root to find the transcript,
// so to cover many sessions use List. When no transcript for the session exists
// under roots, the error matches fs.ErrNotExist, joined with any unreadable
// dir that might have held it.
func Tracked(roots []string, sessionID string) ([]PRRef, error) {
	idx, idxErr := transcriptIndex(roots)
	tf := idx[sessionID]
	if tf == "" {
		notFound := fmt.Errorf("sessions: no transcript for session %q: %w", sessionID, fs.ErrNotExist)
		return nil, errors.Join(notFound, idxErr)
	}
	data, err := os.ReadFile(tf)
	if err != nil {
		return nil, err
	}
	return scanTracked(data), nil
}
