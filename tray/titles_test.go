package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestCodexMenuLabelsUseLatestThreadTitles(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)
	writeFile(t, filepath.Join(dir, "session_index.jsonl"), strings.Join([]string{
		`{"id":"` + thread + `","thread_name":"Initial title"}`,
		`{"id":"` + sid + `","thread_name":"Other chat"}`,
		`{"id":"` + strings.ToUpper(thread) + `","thread_name":"Fix the\n mobile menu"}`,
		`{"id":"` + thread + `","thread_name":`,
	}, "\n"))
	ss := []session{
		{id: thread, agent: agentCodex, name: "portfolio · Codex", state: stOrange},
		{id: sid, agent: agentCodex, name: "portfolio · Codex", state: stOrange},
		{id: "different", name: "portfolio · Claude", state: stOrange},
	}
	var cache titleCache
	cache.label(ss, now)
	for i, want := range []string{
		"🟠  Fix the mobile menu · portfolio · Codex — working",
		"🟠  Other chat · portfolio · Codex — working",
		"🟠  portfolio · Claude — working",
	} {
		if got := sessionLine(ss[i], now); got != want {
			t.Errorf("row %d = %q, want %q", i, got, want)
		}
	}
	if ss[0].id != thread || ss[1].id != sid {
		t.Fatal("titles changed the click targets")
	}
}

func TestRemoteCodexTitlesStayInTheirWindow(t *testing.T) {
	if _, err := os.Stat("/usr/bin/sqlite3"); err != nil {
		t.Skip("system sqlite3 unavailable")
	}
	const conn, workspace = "2231aaf3", "11111111111111111111111111111111"
	cfg, _, p := remoteEditor(t, map[int]string{10: "fd88b6e6", 11: conn})
	win := filepath.Join(cfg, "Code", "logs", "20261218T111531", "window11")
	db := filepath.Join(cfg, "Code", "User", "workspaceStorage", workspace, "state.vscdb")
	if err := os.MkdirAll(filepath.Dir(db), 0700); err != nil {
		t.Fatal(err)
	}
	const sql = `CREATE TABLE ItemTable (key TEXT PRIMARY KEY, value TEXT);
	INSERT INTO ItemTable VALUES ('agentSessions.model.cache', '[
		{"resource":"openai-codex://route/local/` + thread + `","label":"Review calendar filters"},
		{"resource":"openai-codex://route/local/` + sid + `","label":"Hidden chat"},
		{"resource":"file://route/local/` + thread + `","label":"Wrong scheme"}
	]');`
	if _, err := run(3*time.Second, "/usr/bin/sqlite3", "-init", os.DevNull, db, sql); err != nil {
		t.Fatal(err)
	}
	s := session{id: thread, name: "bookslot · Codex · devbox", state: stRed,
		agent: agentCodex, remote: "devbox", via: viaPanel, window: conn}
	key := s.titleKey()
	names := chatTitles{key: {}, {id: thread}: {title: "Local title"}}
	for _, invalid := range []string{"", "../" + workspace, "other"} {
		writeHelper(t, win, os.Getpid(), invalid)
		names.readWindow(conn, p.exes(), cfg)
		if names[key] != (chatLabel{}) {
			t.Fatalf("read an unrelated workspace for %q", invalid)
		}
	}
	writeHelper(t, win, os.Getpid(), workspace)
	writeFile(t, filepath.Join(filepath.Dir(db), "workspace.json"), `{"workspace":"file:///Users/me/Engineering%20Apps.code-workspace"}`)
	names.readWindow(conn, p.exes(), cfg)
	if len(names) != 2 || names[titleKey{id: thread}].title != "Local title" {
		t.Fatalf("unrelated titles changed: %v", names)
	}
	ss := []session{s}
	labelSessions(ss, names)
	if got := sessionLine(ss[0], now); got != "🔴  Review calendar filters · Engineering Apps · Codex · devbox — needs your input" {
		t.Errorf("remote label = %q", got)
	}
	writeFile(t, filepath.Join(filepath.Dir(db), "workspace.json"), `{"workspace":"file:///Users/me/devbox.code-workspace"}`)
	names.readWindow(conn, p.exes(), cfg)
	ss = []session{s}
	labelSessions(ss, names)
	if ss[0].name != "Review calendar filters · Codex · devbox" {
		t.Errorf("duplicated machine and workspace: %q", ss[0].name)
	}
	s.via = viaTerminal
	if s.titleKey().id != "" {
		t.Error("remote CLI got a local chat title")
	}
}

func TestTitleCacheRenamesAndNewChats(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)
	index := filepath.Join(dir, "session_index.jsonl")
	writeFile(t, index, `{"id":"`+thread+`","thread_name":"First"}`)
	s := session{id: thread, agent: agentCodex, name: "app · Codex"}
	cache := titleCache{done: make(chan chatTitles, 1)}
	load := func(ss []session, at time.Time) {
		t.Helper()
		cache.label(ss, at)
		select {
		case cache.names = <-cache.done:
			cache.loading = false
		case <-time.After(2 * time.Second):
			t.Fatal("no names returned")
		}
	}
	load([]session{s}, now)
	writeFile(t, index, `{"id":"`+thread+`","thread_name":"Renamed"}`)
	ss := []session{s}
	cache.label(ss, now.Add(time.Second))
	if ss[0].name != "First · app · Codex" || cache.loading {
		t.Fatal("reloaded for a tool call")
	}
	load([]session{s}, now.Add(time.Minute))
	if cache.names[s.titleKey()].title != "Renamed" {
		t.Fatal("missed a rename")
	}
	next := s
	next.id = sid
	load([]session{s, next}, now.Add(time.Minute+time.Second))
	if len(cache.names) != 2 {
		t.Fatal("new chat did not trigger a refresh")
	}
}

func TestMenuTitleAndCollisions(t *testing.T) {
	if menuTitle(" Codex ") != "" || menuTitle(thread) != "" || menuTitle("A\x00\u202eB\t C") != "AB C" {
		t.Error("unsafe or generic title")
	}
	title := menuTitle(strings.Repeat("界", 70))
	if utf8.RuneCountInString(title) != 60 || !strings.HasSuffix(title, "…") || !utf8.ValidString(title) {
		t.Fatalf("truncated title %q", title)
	}
	one := session{id: thread, name: "app · Codex", agent: agentCodex, state: stOrange}
	two := session{id: sid, name: one.name, agent: agentCodex, state: stRed}
	names := chatTitles{one.titleKey(): {title: title}, two.titleKey(): {title: title}}
	for _, ss := range [][]session{{one, two}, {two, one}} {
		labelSessions(ss, names)
		for _, s := range ss {
			want := "Chat 1 · "
			if s.id == sid {
				want = "Chat 2 · "
			}
			if s.name != want+title+" · app · Codex" {
				t.Fatalf("duplicate title label %q", s.name)
			}
		}
	}
}

func TestWorkspaceNameForLocalChat(t *testing.T) {
	root := t.TempDir()
	win := filepath.Join(root, "logs", "20261228T111111", "window2")
	id := strings.Repeat("a", 32)
	writeHelper(t, win, os.Getpid(), id)
	dir := filepath.Join(root, "User", "workspaceStorage", id)
	if workspaceDir(win) != dir || workspaceName("") != "" {
		t.Fatal("wrong workspace location")
	}
	for raw, want := range map[string]string{
		`{"workspace":"file:///Users/me/personal.code-workspace"}`: "personal",
		`{"folder":"file:///Projects/Example%20Folder/"}`:          "Example Folder",
		`{"folder":"vscode-remote://ssh-remote+box/home/me/foo"}`:  "foo",
		`{"workspace":"file:///Workspaces/123/workspace.json"}`:    "",
		`{"folder":"file:///"}`:                                    "",
		`{"workspace":"https://example.org/other.code-workspace"}`: "",
		`{"workspace":"file:///%ZZ"}`:                              "",
		`garbled`:                                                  "",
	} {
		writeFile(t, filepath.Join(dir, "workspace.json"), raw)
		if got := workspaceName(workspaceDir(win)); got != want {
			t.Errorf("workspaceName(%s) = %q, want %q", raw, got, want)
		}
	}
	s := session{id: thread, agent: agentCodex, pid: 10, name: "first-folder · Codex"}
	names := chatTitles{s.titleKey(): {title: "Test the tray", workspace: "personal"}}
	ss := []session{s}
	labelSessions(ss, names)
	if ss[0].name != "Test the tray · personal · Codex" {
		t.Errorf("menu: %q", ss[0].name)
	}
	s.pid = 20
	ss = []session{s}
	labelSessions(ss, names)
	if ss[0].name != s.name {
		t.Fatal("stale workspace survived a move")
	}
}
