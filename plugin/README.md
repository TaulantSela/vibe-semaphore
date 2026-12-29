# Vibe Semaphore

A traffic light for your coding agents, Claude Code and Codex, in your menu
bar (macOS) or system tray (Windows, Linux). It turns red when a session
needs your input, green when a task has finished and orange while an agent
is working. The menu lists every session, and clicking one brings its tab
forward.

Install it inside Claude Code:

```
/plugin install semaphore --marketplace TaulantSela/vibe-semaphore
```

Vibe Semaphore was called claude-semaphore until version 0.5.0.

## What it installs and runs

- **Hooks** write one small state file per session to `~/.claude/semaphore/`.
  Each file holds the light's state, the agent's process id, the project
  folder and the tools waiting for permission. The session's end deletes
  them. When Codex requests permission, the hook checks the reviewer
  for the current turn in the local transcript. It remembers the turn ID
  during automatic review so the tray can stay orange.
- **`scripts/forward.sh`** runs only on a machine without a screen (Linux
  with neither `DISPLAY` nor `WAYLAND_DISPLAY`, such as a devbox you reach
  over ssh), and only while something listens on its port 47816, which your
  ssh `RemoteForward` carries to your computer. The hooks start it in the
  background, and after an update the new version's first hook replaces the
  old version's. It sends the sessions' states to 127.0.0.1:47816 when they
  change and every 15 seconds, deletes the files of sessions whose process
  has died, and exits when the last session ends.
  With Python 3.7 or later, `scripts/codex_status.py` checks for outstanding
  Codex questions on that machine while the agent works. The report carries
  the resulting color. Question text, answers and question IDs stay local.
- **`scripts/bootstrap.sh`** runs at session start. On first run, and when
  the plugin version changes, it downloads the tray app for your platform
  from this repository's GitHub Releases. It runs the download only if its
  SHA-256 matches the one pinned in [`SHA256SUMS`](SHA256SUMS), and deletes
  it otherwise. It then registers the tray to start at login (a launchd
  agent on macOS, an autostart entry on Linux, the Run registry key on
  Windows) and starts it. GitHub Actions builds the binaries from the Go
  source in the repository's `tray/` folder. On a machine without a screen
  it does nothing. Where it finds a tray from before the rename, it stops
  that tray, removes its start at login and leaves a two-line script at
  its path that starts the new tray.
- **The tray app** reads those state files and Claude Code's session
  registry (`~/.claude/sessions/`). For older Codex hooks, the tray checks
  VS Code's local extension log for automatic review. It checks question
  and reply IDs in active Codex session files and reads titles from the
  local session index. Removing a finished row stores its session ID,
  completion time and remote flag in `~/.claude/semaphore/.removed.json`
  so the tray can keep it hidden until its next turn or until you restore it.
  An optional VS Code extension opens or
  selects Codex editor tabs by thread ID and lets the tray find the window's
  workspace name and Remote SSH titles on your computer.
  The tray also listens on 127.0.0.1:47816, the
  port that keeps it to one copy, where it accepts small status reports from
  remote machines that forward the port over ssh. It makes no network
  requests and sends nothing anywhere. When a newer version has been out for
  a day, its menu shows **Update available**.
- **Network access** is the bootstrap's alone: the download above, and at
  most once a day a request for the latest release's version number, which
  sends nothing about you. Set `SEMAPHORE_NO_UPDATE_CHECK=1` to turn the
  check off. The forwarder only connects to 127.0.0.1.

## More

Full documentation, uninstall steps and source:
<https://github.com/TaulantSela/vibe-semaphore>
