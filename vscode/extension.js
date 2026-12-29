// Run in the local UI host, including for Remote SSH. The tray knows the
// owning window's log directory. Keep chat titles and paths out of the marker.
const fs = require('node:fs')
const path = require('node:path')

const editor = 'chatgpt.conversationEditor'
const route = /^\/local\/([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})$/i

function findTab(vscode, id) {
  let found
  for (const group of vscode.window.tabGroups.all) {
    for (const tab of group.tabs) {
      const { input } = tab
      if (!(input instanceof vscode.TabInputCustom) || input.viewType !== editor) continue
      const { uri } = input
      if (uri.scheme !== 'openai-codex' || uri.authority !== 'route' ||
          uri.path.toLowerCase() !== '/local/' + id) continue
      if (group.isActive) return tab
      found ??= tab
    }
  }
  return found
}

function register(vscode, context) {
  const dir = context.logUri.fsPath
  const window = /^window([1-9][0-9]*)$/.exec(path.basename(path.dirname(path.dirname(dir))))
  if (!window || context.logUri.scheme !== 'file') return

  const file = path.join(dir, 'window.json')
  const temp = file + '.' + process.pid

  context.subscriptions.push(
    vscode.window.registerUriHandler({
      async handleUri(uri) {
        // A link can reach another window if its original window closed.
        if (uri.query !== 'windowId=' + window[1] || uri.fragment) return
        const match = route.exec(uri.path)
        if (!match) return
        const id = match[1].toLowerCase()
        const tab = findTab(vscode, id)
        // New panels have a generic URI. Use Codex's thread-specific
        // resource for those, sidebar chats and tabs that have been closed.
        const resource = tab?.input.uri ?? vscode.Uri.from({
          scheme: 'openai-codex', authority: 'route', path: '/local/' + id,
        })
        await vscode.commands.executeCommand('vscode.openWith', resource, editor, {
          viewColumn: tab?.group.viewColumn ?? vscode.ViewColumn.Active,
          preserveFocus: false,
          preview: tab?.isPreview ?? false,
        })
      },
    }),
    { dispose() {
      try {
        if (JSON.parse(fs.readFileSync(file, 'utf8')).pid === process.pid) fs.unlinkSync(file)
      } catch { /* the log directory may have been removed */ }
    } },
  )
  // The opaque workspace ID lets the local tray look up Remote SSH titles
  // in this window's Sessions list, even for chats with no editor yet.
  const workspace = context.storageUri?.path.match(/\/workspaceStorage\/([0-9a-f]{32})\/[^/]+$/i)?.[1]
  fs.mkdirSync(dir, { recursive: true })
  fs.writeFileSync(temp, JSON.stringify({ pid: process.pid, workspace }), { mode: 0o600 })
  fs.renameSync(temp, file)
}

exports.activate = context => register(require('vscode'), context)
exports.register = register
