package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReviewStatusForOlderCodexHooks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Codex.log")
	line := func(id, reviewer string, d time.Duration) string {
		return logLine(at(d), "[extension-app-server-manager] Reasoning summary turn-start config resolved cloudFollowUp=false conversationId="+
			id+" requestApprovalsReviewer=auto_review resolvedApprovalsReviewer="+reviewer+" summary=auto")
	}
	if autoReviewed(path, thread, t0) {
		t.Fatal("unknown reviewer hid permission")
	}
	for _, tc := range []struct {
		name string
		body string
		want bool
	}{
		{"automatic", line(thread, "auto_review", 0), true},
		{"earlier name", line(thread, "guardian_subagent", 0), true},
		{"real prompt", line(thread, "auto_review", -time.Hour) + line(thread, "user", 0), false},
		{"new mode", line(thread, "auto_review", -time.Hour) + line(thread, "other", 0), false},
		{"later change", line(thread, "auto_review", time.Minute), false},
		{"overlapping chats", line(thread, "user", 0) + line(sid, "auto_review", 0), false},
		{"same prefix", line(thread+"a", "auto_review", 0), false},
		{"not turn metadata", strings.Replace(line(thread, "auto_review", 0), "turn-start", "example", 1), false},
		{"long log", strings.Repeat("x", firstRead+1) + "\n" + line(thread, "auto_review", 0), true},
		{"long active turn", line(thread, "auto_review", 0) + strings.Repeat("x", firstRead+1), true},
	} {
		writeFile(t, path, tc.body)
		if got := autoReviewed(path, thread, t0); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestAutoReviewCannotHideQuestions(t *testing.T) {
	dir := t.TempDir()
	h := hookFile{mtime: t0, pid: os.Getpid(), state: stRed, agent: agentCodex}
	for _, tc := range []struct {
		pending string
		want    string
	}{
		{"main Bash\n", stOrange},
		{"main apply_patch\nmain mcp__example__tool\n", stOrange},
		{"main request_user_input\n", stRed},
		{"main Bash\nmain request_user_input\n", stRed},
		{"main AskUserQuestion\n", stRed},
		{"main unknown\n", stRed},
		{"", stRed},
	} {
		writeFile(t, filepath.Join(dir, thread+".pending"), tc.pending)
		tr := tracker{reviews: map[string]reviewCheck{thread: {pid: h.pid, at: t0, auto: true}}}
		hooks := map[string]hookFile{thread: h}
		tr.checkReviews(hooks, dir)
		if got := hooks[thread].state; got != tc.want {
			t.Errorf("%q: got %s, want %s", tc.pending, got, tc.want)
		}
		tr.checkReviews(nil, dir)
		if len(tr.reviews) > 0 {
			t.Error("cached approval outlived the dialog")
		}
	}
}
