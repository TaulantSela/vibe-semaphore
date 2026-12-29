package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fyne.io/systray"
)

func TestRemoveFinishedOnly(t *testing.T) {
	dir := t.TempDir()
	fresh := session{id: "fresh", state: stGreen, since: now, name: "private chat", finished: true}
	old := session{id: "old", state: stIdle, since: now.Add(-time.Hour), finished: true}
	tr := tracker{removed: loadRemoved(dir), sessions: []session{
		fresh, old, {id: "waiting", state: stRed}, {id: "working", state: stOrange}, {id: "idle", state: stIdle},
	}}
	// A stale click with a matching id must still check the current state.
	click := removedTurns{}
	for _, s := range tr.sessions {
		click[s.id] = finishedTurn(s)
	}
	tr.removeFinished(click)
	if len(tr.removed) != 2 {
		t.Fatalf("wrong selection: %v", tr.removed)
	}
	hook := filepath.Join(dir, fresh.id)
	writeFile(t, hook, "green\n")
	if err := tr.removed.save(dir); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, removedFile))
	if err != nil || strings.Contains(string(data), fresh.name) {
		t.Fatal("could not store removal privately")
	}
	again := loadRemoved(dir)
	ss := again.visible(append([]session(nil), tr.sessions...))
	if len(ss) != 3 || ss[0].id != "waiting" || ss[1].id != "working" || ss[2].id != "idle" {
		t.Fatalf("left %v", ss)
	}
	fresh.state = stIdle // seen or expired
	if len(again.visible([]session{fresh})) != 0 {
		t.Fatal("green became gray and returned")
	}
	if h := readHooks(dir); len(h) != 1 || h[fresh.id].state != stGreen {
		t.Fatal("hook files changed")
	}
	clear(again)
	if err := again.save(dir); err != nil {
		t.Fatal(err)
	}
	if len(loadRemoved(dir).visible(tr.sessions)) != 5 {
		t.Fatal("restore failed")
	}
	writeFile(t, filepath.Join(dir, removedFile), "bad json")
	if len(loadRemoved(dir)) != 0 {
		t.Fatal("bad data hid a chat")
	}
}

func TestRemovalExpiresWithThatFinish(t *testing.T) {
	for _, remote := range []string{"", "box"} {
		done := session{id: "chat", remote: remote, since: now, finished: true, state: stGreen}
		click := removedTurns{done.id: finishedTurn(done)}
		next := done
		next.since = now.Add(time.Nanosecond)
		if remote != "" {
			if len(click.visible([]session{next})) != 0 {
				t.Fatal("heartbeat jitter undid a removal")
			}
			next.since = now.Add(3 * time.Second)
		}
		tr := tracker{removed: removedTurns{}, sessions: []session{next}}
		tr.removeFinished(click)
		if len(tr.removed) != 0 {
			t.Fatal("delayed click hid a new turn")
		}
		if len(click.visible([]session{next})) != 1 || len(click) != 0 {
			t.Fatal("new finish stayed hidden")
		}
		for _, color := range []string{stRed, stOrange, stIdle} {
			click[done.id] = finishedTurn(done)
			active := done
			active.finished, active.state = false, color
			if len(click.visible([]session{active})) != 1 || len(click) != 0 {
				t.Fatal("resumed chat stayed hidden", color)
			}
		}
	}
}

func TestRemovalMenuSnapshotsFinishedRows(t *testing.T) {
	// Preallocate inert menu items to exercise rendering without starting a GUI.
	item := func() *removalItem { return &removalItem{item: &systray.MenuItem{}} }
	m := removalMenu{all: item(), parent: &systray.MenuItem{}, restore: &systray.MenuItem{}}
	tr := tracker{removed: removedTurns{}, sessions: []session{{id: "busy", state: stOrange}}}
	for i := 0; i < maxSlots+1; i++ {
		id := fmt.Sprintf("chat-%d", i)
		m.rows = append(m.rows, item())
		tr.sessions = append(tr.sessions, session{id: id, name: id, state: stIdle, finished: true, since: now})
	}
	shown := map[*systray.MenuItem]bool{}
	texts := map[*systray.MenuItem]string{}
	draw := func() {
		m.render(&tr, now, func(it *systray.MenuItem, s string) { texts[it] = s }, func(it *systray.MenuItem, on bool) { shown[it] = on })
	}
	draw()
	all := *m.all.selection.Load()
	if !shown[m.parent] || shown[m.restore] || len(all) != maxSlots+1 || !strings.Contains(texts[m.rows[0].item], "chat-0") {
		t.Fatal("wrong submenu contents")
	}
	single := *m.rows[0].selection.Load()
	tr.sessions[1], tr.sessions[2] = tr.sessions[2], tr.sessions[1]
	draw()
	tr.removeFinished(single)
	if _, ok := tr.removed["chat-0"]; !ok || len(tr.removed) != 1 {
		t.Fatal("reorder changed queued selection")
	}
	tr.removeFinished(all)
	tr.sessions = tr.removed.visible(tr.sessions)
	tr.hidden = len(tr.removed)
	draw()
	if shown[m.parent] || !shown[m.restore] || m.rows[0].selection.Load() != nil || len(tr.sessions) != 1 || tr.sessions[0].id != "busy" {
		t.Fatal("remove all affected running sessions or left stale rows")
	}
}
