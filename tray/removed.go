package main

// Removing a menu row is local to this tray. Keep only enough information
// to recognize this particular finish when hooks or SSH report it again.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"fyne.io/systray"
)

type finish struct {
	At     time.Time `json:"at"`
	Remote bool      `json:"remote,omitempty"`
}

type removedTurns map[string]finish

func finishedTurn(s session) finish {
	return finish{At: s.since, Remote: s.remote != ""}
}

func (f finish) matches(s session) bool {
	if !s.finished || (s.state != stGreen && s.state != stIdle) || f.Remote != (s.remote != "") {
		return false
	}
	if f.Remote {
		// SSH reports a whole-second age, measured just before sending.
		// A working/waiting report always cancels a dismissal immediately.
		return s.since.Sub(f.At).Abs() <= 2*time.Second
	}
	return s.since.Equal(f.At)
}

func (removed removedTurns) visible(ss []session) []session {
	out := ss[:0]
	for _, s := range ss {
		if f, ok := removed[s.id]; ok {
			if f.matches(s) {
				continue
			}
			delete(removed, s.id)
		}
		out = append(out, s)
	}
	return out
}

const removedFile = ".removed.json"

func loadRemoved(dir string) removedTurns {
	var removed removedTurns
	raw, err := os.ReadFile(filepath.Join(dir, removedFile))
	if err != nil || json.Unmarshal(raw, &removed) != nil || removed == nil {
		return removedTurns{}
	}
	return removed
}

func (removed removedTurns) save(dir string) error {
	path := filepath.Join(dir, removedFile)
	if len(removed) == 0 {
		err := os.Remove(path)
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	f, err := os.CreateTemp(dir, ".removed-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(removed)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

// A queued click refers to the displayed completions. Recheck each one
// against the latest list so a later turn of the same chat stays visible.
func (t *tracker) removeFinished(selected removedTurns) {
	for _, s := range t.sessions {
		if f, ok := selected[s.id]; ok && f.matches(s) {
			t.removed[s.id] = f
		}
	}
}

type removalItem struct {
	item      *systray.MenuItem
	selection atomic.Pointer[removedTurns]
}

type removalMenu struct {
	parent, restore *systray.MenuItem
	all             *removalItem
	rows            []*removalItem
	clicks          chan removedTurns
}

func newRemovalMenu() *removalMenu {
	menu := &removalMenu{
		parent: systray.AddMenuItem("Remove finished sessions", "Remove rows from this menu and keep the chats"),
		clicks: make(chan removedTurns, 1),
	}
	menu.all = menu.add()
	menu.parent.AddSeparator()
	menu.restore = systray.AddMenuItem("Restore removed sessions", "Show removed rows again")
	return menu
}

func (m *removalMenu) add() *removalItem {
	row := &removalItem{item: m.parent.AddSubMenuItem("", "Remove from this menu only")}
	go func() {
		for range row.item.ClickedCh {
			if selection := row.selection.Load(); selection != nil {
				m.clicks <- *selection
			}
		}
	}()
	return row
}

// Grow the submenu only as needed. A finished row outside the main menu's
// ten slots can still be removed individually.
func (m *removalMenu) render(t *tracker, now time.Time, text func(*systray.MenuItem, string), show func(*systray.MenuItem, bool)) {
	all := removedTurns{}
	for _, s := range t.sessions {
		if !s.finished {
			continue
		}
		i := len(all)
		if i == len(m.rows) {
			m.rows = append(m.rows, m.add())
		}
		row := m.rows[i]
		all[s.id] = finishedTurn(s)
		text(row.item, sessionLine(s, now))
		row.selection.Store(&removedTurns{s.id: all[s.id]})
		show(row.item, true)
	}
	for _, row := range m.rows[len(all):] {
		row.selection.Store(nil)
		show(row.item, false)
	}
	text(m.all.item, fmt.Sprintf("Remove all (%d)", len(all)))
	m.all.selection.Store(&all)
	show(m.parent, len(all) > 0)
	show(m.restore, t.hidden > 0)
}
