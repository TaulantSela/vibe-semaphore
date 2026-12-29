package main

// Codex keeps running an older copy of the hooks during upgrades, and a
// plugin update needs a fresh trust decision. For those hooks only, check
// the VS Code extension's resolved turn settings before showing an approval
// as red. Asynchronous questions need a separate check both while
// Codex is working and when the turn stops.

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type reviewCheck struct {
	pid       int
	at        time.Time
	auto      bool
	questions questionLog
}

func (t *tracker) checkReviews(hooks map[string]hookFile, dir string) {
	current := make(map[string]reviewCheck)
	for id, h := range hooks {
		if (h.state != stRed && h.state != stOrange) || h.agent != agentCodex || !threadIDRe.MatchString(id) {
			continue
		}
		check := t.reviews[id]
		if check.pid != h.pid {
			check = reviewCheck{pid: h.pid}
		}
		// A real permission dialog or blocking question always wins. Only
		// a red Stop with no pending file can turn green from the journal.
		if h.state == stRed {
			pending, err := os.ReadFile(filepath.Join(dir, id+".pending"))
			if !os.IsNotExist(err) {
				if err != nil || h.pid <= 0 || h.reviewerChecked || !approvalsOnly(string(pending)) {
					continue
				}
				if !check.at.Equal(h.mtime) {
					check.at, check.auto = h.mtime, false
					cfg, _ := os.UserConfigDir()
					tg := resolve(session{id: id, pid: h.pid, agent: agentCodex}, system, cfg)
					if tg.logs != "" {
						log := extensionLog(tg.logs, codexExtension, "Codex.log")
						check.auto = autoReviewed(log, id, h.mtime)
					}
				}
				if !check.auto {
					current[id] = check
					continue
				}
				h.state = stOrange
			}
		}
		q := &check.questions
		if q.update(id) {
			switch {
			case h.state == stOrange && q.waiting():
				h.state, h.mtime = stRed, q.asked
			case h.state == stRed && q.finishedAt(h.mtime):
				h.state = stGreen
			}
		}
		current[id] = check
		hooks[id] = h
	}
	t.reviews = current
}

func approvalsOnly(pending string) bool {
	for _, line := range strings.Split(strings.TrimSpace(pending), "\n") {
		agent, tool, ok := strings.Cut(line, " ")
		if !ok || agent != "main" || !(tool == "Bash" || tool == "apply_patch" || strings.HasPrefix(tool, "mcp__")) {
			return false
		}
	}
	return true
}

// Look backwards for the most recent turn of this thread. Unrecognised
// settings and a rotated or missing log leave the approval visible.
func autoReviewed(path, id string, since time.Time) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return false
	}
	buf := make([]byte, min(info.Size(), maxCatchUp))
	n, _ := f.ReadAt(buf, info.Size()-int64(len(buf)))
	buf = buf[:n]
	start := []byte("] [extension-app-server-manager] Reasoning summary turn-start config resolved ")
	thread := []byte(" conversationId=" + id + " ")
	for len(buf) > 0 {
		i := bytes.LastIndexByte(buf, '\n')
		line := buf[i+1:]
		buf = buf[:max(0, i)]
		if !bytes.Contains(line, start) || !bytes.Contains(line, thread) {
			continue
		}
		at, err := time.ParseInLocation(logTimeLayout, string(line[:len(logTimeLayout)]), time.Local)
		if err != nil || at.After(since) {
			return false
		}
		for _, field := range bytes.Fields(line) {
			if bytes.HasPrefix(field, []byte("resolvedApprovalsReviewer=")) {
				return string(field) == "resolvedApprovalsReviewer=auto_review" ||
					string(field) == "resolvedApprovalsReviewer=guardian_subagent"
			}
		}
		return false
	}
	return false
}
