package main

// Titles are display-only. They never choose which thread or window to open.
// Look up only known threads, locally, without copying titles into hook files
// or sending them over the forwarding port.

import (
	"bufio"
	"encoding/json"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type titleKey struct {
	id, window string // empty window for Codex on this machine
	pid        int    // a local thread can move to another window on resume
}

func (s session) titleKey() titleKey {
	if s.agent != agentCodex || !threadIDRe.MatchString(s.id) {
		return titleKey{}
	}
	if s.remote != "" {
		if s.via != viaPanel || !remoteConnRe.MatchString(s.window) {
			return titleKey{}
		}
		return titleKey{id: strings.ToLower(s.id), window: s.window}
	}
	return titleKey{id: strings.ToLower(s.id), pid: s.pid}
}

type chatLabel struct{ title, workspace string }
type chatTitles map[titleKey]chatLabel

// Read the index and look up editor windows off the menu's event loop.
// Fetch a new thread immediately. Recheck for renames and late titles on
// a timer, never for each tool call. A CLI invocation needs its result now.
type titleCache struct {
	names   chatTitles
	next    time.Time
	loading bool
	done    chan chatTitles
}

func (c *titleCache) label(ss []session, now time.Time) {
	keys := chatTitles{}
	changed := false
	for _, s := range ss {
		if k := s.titleKey(); k.id != "" {
			keys[k] = chatLabel{}
			if _, ok := c.names[k]; !ok {
				changed = true
			}
		}
	}
	if len(keys) == 0 {
		c.names = nil
	} else if !c.loading && (changed || !now.Before(c.next)) {
		if c.done == nil {
			c.names = readTitles(keys)
		} else {
			c.loading = true
			go func() { c.done <- readTitles(keys) }()
		}
		c.next = now.Add(30 * time.Second)
	}
	labelSessions(ss, c.names)
}

func readTitles(keys chatTitles) chatTitles {
	cfg, _ := os.UserConfigDir()
	local := map[string]titleKey{}
	workspaces := map[int]string{}
	windows := map[string]bool{}
	for k := range keys {
		if k.window == "" {
			local[k.id] = k
			if _, seen := workspaces[k.pid]; !seen && k.pid > 0 {
				target := resolve(session{id: k.id, pid: k.pid, agent: agentCodex}, system, cfg)
				if strings.Contains(target.url, "://"+tabExtension+"/") {
					workspaces[k.pid] = workspaceName(workspaceDir(target.logs))
				} else {
					workspaces[k.pid] = ""
				}
			}
			keys[k] = chatLabel{workspace: workspaces[k.pid]}
		} else {
			windows[k.window] = true
		}
	}
	if dir := codexHome(); len(local) > 0 && dir != "" {
		keys.readIndex(filepath.Join(dir, "session_index.jsonl"), local)
	}
	if cfg != "" && len(windows) > 0 {
		exes := system.exes()
		for conn := range windows {
			keys.readWindow(conn, exes, cfg)
		}
	}
	return keys
}

func codexHome() string {
	if dir := os.Getenv("CODEX_HOME"); dir != "" {
		return dir
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".codex")
	}
	return ""
}

// Codex appends a new entry on a rename. The last complete entry wins.
func (names chatTitles) readIndex(path string, local map[string]titleKey) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	for scan.Scan() {
		var entry struct {
			ID   string `json:"id"`
			Name string `json:"thread_name"`
		}
		if json.Unmarshal(scan.Bytes(), &entry) == nil {
			if k, ok := local[strings.ToLower(entry.ID)]; ok {
				label := names[k]
				label.title = menuTitle(entry.Name)
				names[k] = label
			}
		}
	}
}

var workspaceID = regexp.MustCompile(`^[0-9a-fA-F]{32}$`)

// A VS Code workspace can have many roots. The folder Codex used for
// its first prompt often has little to do with the window's name.
func workspaceDir(logs string) string {
	w, ok := tabHelper(logs, 0)
	if !ok || !workspaceID.MatchString(w.Workspace) {
		return ""
	}
	// <user data>/logs/<run>/windowN
	return filepath.Join(logs, "..", "..", "..", "User", "workspaceStorage", w.Workspace)
}

func workspaceName(dir string) string {
	if dir == "" {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(dir, "workspace.json"))
	var entry struct{ Workspace, Folder string }
	if err != nil || json.Unmarshal(raw, &entry) != nil {
		return ""
	}
	uri := entry.Workspace
	if uri == "" {
		uri = entry.Folder
	}
	u, err := url.Parse(uri)
	if err != nil || (u.Scheme != "file" && u.Scheme != "vscode-remote") {
		return ""
	}
	name := path.Base(u.Path)
	if entry.Workspace != "" {
		var ok bool
		name, ok = strings.CutSuffix(name, ".code-workspace")
		if !ok {
			return ""
		}
	}
	if name == "." || name == "/" || name == ".." {
		return ""
	}
	return strings.TrimSpace(printable(name, 64))
}

// A Remote SSH thread's Codex index lives on the other machine. VS Code
// already caches its Sessions list locally, including sidebar-only chats.
// Use just this window's workspace and Codex resources. An unavailable
// sqlite3 or a different cache format simply leaves the project label.
func (names chatTitles) readWindow(conn string, exes []string, cfg string) {
	_, _, logs := remoteWindow(conn, exes, cfg)
	dir := workspaceDir(logs)
	if dir == "" {
		return
	}
	workspace := workspaceName(dir)
	for k := range names {
		if k.window == conn {
			names[k] = chatLabel{workspace: workspace}
		}
	}
	db := filepath.Join(dir, "state.vscdb")
	const query = "SELECT value FROM ItemTable WHERE key='agentSessions.model.cache' AND length(value)<=4194304"
	raw, err := run(time.Second, "/usr/bin/sqlite3", "-readonly", "-init", os.DevNull, db, query)
	if err != nil {
		return
	}
	var items []struct{ Resource, Label string }
	if json.Unmarshal([]byte(raw), &items) != nil {
		return
	}
	for _, item := range items {
		id, ok := strings.CutPrefix(item.Resource, "openai-codex://route/local/")
		k := titleKey{id: strings.ToLower(id), window: conn}
		if _, wanted := names[k]; ok && wanted {
			names[k] = chatLabel{title: menuTitle(item.Label), workspace: workspace}
		}
	}
}

// Keep status and project in view even when a title spans multiple lines.
func menuTitle(s string) string {
	const limit = 60
	s = strings.TrimSpace(printable(strings.Join(strings.Fields(s), " "), limit+1))
	if strings.EqualFold(s, "Codex") || threadIDRe.MatchString(s) {
		return ""
	}
	if r := []rune(s); len(r) > limit {
		return strings.TrimSpace(string(r[:limit-1])) + "…"
	}
	return s
}
