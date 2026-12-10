package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/jhoblitt/claude-pr/sessions"
)

// fetchMRStatus returns a compact live status for a GitLab MR via `glab`, in the
// same shape as the GitHub path: "OPEN draft ✓", "MERGED", "CLOSED ✗", or
// "status? <reason>".
func fetchMRStatus(p sessions.PRRef) string {
	host, project, iid, ok := sessions.ParseMRURL(p.URL)
	if !ok {
		return "status? unparseable MR url"
	}
	ctx, cancel := context.WithTimeout(context.Background(), statusTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "glab", "mr", "view", strconv.Itoa(iid), "-R", project, "-F", "json")
	cmd.WaitDelay = 5 * time.Second
	cmd.Env = append(os.Environ(), "GITLAB_HOST="+host) // select the self-hosted instance + its token
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return "status? glab timed out"
		}
		msg := strings.TrimSpace(errb.String())
		if i := strings.IndexByte(msg, '\n'); i >= 0 {
			msg = msg[:i]
		}
		if msg == "" {
			msg = err.Error()
		}
		return "status? " + msg
	}
	return formatGitLabMR(out.Bytes())
}

// formatGitLabMR renders `glab mr view -F json` output into the compact status
// string. It is split out from the exec so it can be unit-tested with fixtures.
func formatGitLabMR(jsonOut []byte) string {
	var v struct {
		State          string `json:"state"`
		Draft          bool   `json:"draft"`
		WorkInProgress bool   `json:"work_in_progress"`
		Pipeline       *struct {
			Status string `json:"status"`
		} `json:"pipeline"`
		HeadPipeline *struct {
			Status string `json:"status"`
		} `json:"head_pipeline"`
	}
	if json.Unmarshal(jsonOut, &v) != nil {
		return "status? parse error"
	}
	state := strings.ToUpper(v.State)
	switch v.State {
	case "opened":
		state = "OPEN"
	case "merged":
		state = "MERGED"
	case "closed":
		state = "CLOSED"
	case "locked":
		state = "LOCKED"
	}
	parts := []string{state}
	if state == "OPEN" && (v.Draft || v.WorkInProgress) {
		parts = append(parts, "draft")
	}
	pstatus := ""
	if v.HeadPipeline != nil {
		pstatus = v.HeadPipeline.Status
	} else if v.Pipeline != nil {
		pstatus = v.Pipeline.Status
	}
	switch pstatus {
	case "success":
		parts = append(parts, "✓")
	case "failed":
		parts = append(parts, "✗")
	case "running", "pending", "created", "preparing", "waiting_for_resource", "scheduled":
		parts = append(parts, "⧖")
	}
	return strings.Join(parts, " ")
}
