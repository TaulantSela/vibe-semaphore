const assert = require('node:assert/strict')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const test = require('node:test')
const { register } = require('./extension')

const first = '01234567-1000-7000-8000-000000000001'
const second = '01234567-2000-7000-8000-000000000002'
const editor = 'chatgpt.conversationEditor'
const workspace = 'a'.repeat(32)

class TabInputCustom {
  constructor(id) {
    this.viewType = editor
    this.uri = { scheme: 'openai-codex', authority: 'route', path: '/local/' + id }
  }
}

function setup(t, storageUri = { path: '/private/workspaceStorage/' + workspace + '/taulantsela.vibe-semaphore-tabs' }) {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'vibe-tabs-'))
  const dir = path.join(root, 'window12', 'exthost', 'taulantsela.vibe-semaphore-tabs')
  const file = path.join(dir, 'window.json')
  const context = { logUri: { scheme: 'file', fsPath: dir }, storageUri, subscriptions: [] }
  const groups = [1, 2].map(viewColumn => ({ viewColumn, tabs: [] }))
  const calls = []
  let handler
  const vscode = {
    TabInputCustom,
    ViewColumn: { Active: -1 },
    Uri: { from: parts => ({ ...parts }) },
    window: {
      tabGroups: { all: groups },
      registerUriHandler(obj) { handler = obj },
    },
    commands: { executeCommand(...args) { calls.push(args) } },
  }
  function add(id, group) {
    const tab = { input: new TabInputCustom(id), group, isPreview: false, label: 'private' }
    group.tabs.push(tab)
    return tab
  }
  add(first, groups[0])
  add(second, groups[1])
  register(vscode, context)
  function dispose() {
    for (const entry of context.subscriptions.splice(0)) entry?.dispose()
  }
  t.after(() => {
    dispose()
    fs.rmSync(root, { recursive: true })
  })
  return {
    calls, groups, add, file, dispose,
    list: () => JSON.parse(fs.readFileSync(file, 'utf8')),
    click: (id, query = 'windowId=12', fragment = '') => handler.handleUri({ path: '/local/' + id, query, fragment }),
  }
}

test('publishes no chat data and selects the exact tab in its editor group', async t => {
  const { list, calls, click, groups, dispose, file } = setup(t)
  assert.deepEqual(list(), { pid: process.pid, workspace })
  const tab = groups[1].tabs[0]
  tab.isPreview = true
  await click(second)
  assert.deepEqual(calls, [['vscode.openWith', tab.input.uri, editor,
    { viewColumn: 2, preview: true, preserveFocus: false }]])
  dispose()
  assert.equal(fs.existsSync(file), false)
})

test('a misrouted or malformed link cannot open a chat', async t => {
  const { calls, click } = setup(t)
  await click(first, 'windowId=1')
  await click(first, '')
  await click(first, 'windowId=12&windowId=1')
  await click(first + '/extra')
  await click(first, 'windowId=12', 'fragment')
  await click('../settings')
  assert.deepEqual(calls, [])
})

test('opens a pinned editor for a sidebar or closed chat and reuses it on the next click', async t => {
  const { calls, click, groups, list, add } = setup(t, null)
  assert.deepEqual(list(), { pid: process.pid })
  const g = groups[0]
  g.tabs[0].input.viewType = 'unrelated'
  add(first, g).input.uri.scheme = 'file'
  add(first, g).input.uri.authority = 'elsewhere'
  add(first, g).input.uri.path = '/extension/panel/new'
  g.tabs.push({ input: { ...new TabInputCustom(first) } }, { input: undefined })
  await click(first)
  assert.deepEqual(calls, [['vscode.openWith', new TabInputCustom(first).uri, editor,
    { viewColumn: -1, preview: false, preserveFocus: false }]])
  const tab = add(first, groups[1])
  await click(first)
  assert.equal(calls[1][1], tab.input.uri)
  assert.equal(calls[1][3].viewColumn, 2)
})

test('prefers an active split and never publishes arbitrary storage paths', async t => {
  const { calls, click, groups, list, add } = setup(t, { path: '/workspaceStorage/other/private' })
  assert.deepEqual(list(), { pid: process.pid })
  groups[1].isActive = true
  const tab = add(first, groups[1])
  await click(first)
  assert.equal(calls[0][1], tab.input.uri)
})
