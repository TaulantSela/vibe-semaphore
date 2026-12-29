# Vibe Semaphore Tabs for VS Code

This optional extension opens Codex conversations as editor tabs when you
click them in the Vibe Semaphore tray. Install it in your **local** VS Code
window, including when you use Remote SSH.

Click a Codex row in the tray. VS Code may ask to let Vibe Semaphore Tabs
open the link. The extension verifies the window and thread ID, then selects
the tab in its existing editor group. If the chat is closed or only in the
sidebar, the extension opens it in a pinned editor tab.

A **New Codex Agent** editor can keep a generic address after a chat
starts. The first click opens a tab with that conversation's own address
and leaves the generic editor alone. Later clicks reuse the named tab.

The extension writes the local extension host process ID and, when available,
the workspace storage ID to `window.json` in its log folder. That lets the
tray find this window's Sessions list for Remote SSH titles. The extension
reads no messages, saves no titles and makes no network requests. Uninstalling
it restores the tray's usual sidebar links.
