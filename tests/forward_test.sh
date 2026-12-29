#!/bin/bash
# Scenario tests for forwarding: on a machine without a screen, state.sh hands
# every change to one forwarder (plugin/scripts/forward.sh), which posts the
# machine's sessions to the tray's port. On a devbox an ssh RemoteForward
# carries that port to your computer; here a stand-in tray listens on a random
# local port and keeps every report it receives.
#
# Usage: tests/forward_test.sh

set -u
cd "$(dirname "$0")/.."
SCRIPT=plugin/scripts/state.sh
W=$(mktemp -d)
export CODEX_HOME="$W/codex"
export SEMAPHORE_STATE_DIR="$W/state" SEMAPHORE_FORWARD=1 SEMAPHORE_BEAT=1
mkdir -p "$SEMAPHORE_STATE_DIR" "$W/posts"
LOCK="$SEMAPHORE_STATE_DIR/.forward"
FAILS=0
STUB_PID=
KILL= # stand-ins for an editor and its terminals

forwarder() { cat "$LOCK/pid" 2>/dev/null; }
cleanup() {
  local p
  p=$(forwarder)
  [ -n "$p" ] && kill "$p" 2>/dev/null
  stop_stub
  [ -z "$KILL" ] || kill $KILL 2>/dev/null
  [ -S "$W/tmux.sock" ] && tmux -S "$W/tmux.sock" kill-server 2>/dev/null
  rm -rf "$W"
}
trap cleanup EXIT

ok()   { printf '  ok    %s\n' "$1"; }
fail() { printf '  FAIL  %s\n' "$1"; FAILS=$((FAILS + 1)); }
check() { if eval "$2"; then ok "$1"; else fail "$1"; fi; }
# eventually <what> <condition> [tenths]: wait up to 5 s (or that many tenths
# of a second) for the condition.
eventually() {
  local i
  for i in $(seq 1 "${3:-50}"); do
    eval "$2" && { ok "$1"; return; }
    sleep 0.1
  done
  fail "$1"
}
# quietly <condition>: wait up to 5 s for it, printing nothing.
quietly() {
  local i
  for i in $(seq 1 50); do eval "$1" && return 0; sleep 0.1; done
  return 1
}

# The stand-in tray: answers every report with 204 and keeps it as posts/NNNN.
cat > "$W/tray.py" <<'EOF'
import http.server, os, socketserver, sys
posts, portfile = sys.argv[1], sys.argv[2]
class Tray(http.server.BaseHTTPRequestHandler):
    def do_POST(self):
        body = self.rfile.read(int(self.headers.get("Content-Length") or 0))
        if self.headers.get("X-Semaphore") != "1":
            self.send_response(403); self.end_headers(); return
        tmp = os.path.join(posts, ".tmp")
        with open(tmp, "wb") as f:
            f.write(body)
        os.rename(tmp, os.path.join(posts, "%04d" % len(os.listdir(posts))))
        self.send_response(204); self.end_headers()
    def log_message(self, *args):
        pass
# Not http.server.HTTPServer: it looks up 127.0.0.1's name when it binds, and
# on GitHub's Intel Macs this stand-in then missed stub()'s wait.
srv = socketserver.TCPServer(("127.0.0.1", 0), Tray)
with open(portfile + ".tmp", "w") as f:
    f.write(str(srv.server_address[1]))
os.rename(portfile + ".tmp", portfile)
srv.serve_forever()
EOF
# A port where something listens but no tray answers: what ssh's end of a
# RemoteForward looks like while the tray is not running. Counts connections.
cat > "$W/silent.py" <<'EOF'
import os, socket, sys
portfile, countfile = sys.argv[1], sys.argv[2]
s = socket.socket()
s.bind(("127.0.0.1", 0))
s.listen(16)
with open(portfile + ".tmp", "w") as f:
    f.write(str(s.getsockname()[1]))
os.rename(portfile + ".tmp", portfile)
held = []
while True:
    c, _ = s.accept()
    held.append(c)
    with open(countfile, "w") as f:
        f.write(str(len(held)))
EOF

stop_stub() {
  [ -n "$STUB_PID" ] || return 0
  { kill "$STUB_PID" && wait "$STUB_PID"; } 2>/dev/null
  STUB_PID=
}
# stub <script> [args]: start a stand-in and point SEMAPHORE_PORT at it.
stub() {
  stop_stub
  rm -f "$W/port"
  python3 "$W/$1" "${@:2}" &
  STUB_PID=$!
  for _ in $(seq 1 200); do [ -s "$W/port" ] && break; sleep 0.1; done
  [ -s "$W/port" ] || { echo "the stand-in $1 never wrote its port file" >&2; exit 1; }
  export SEMAPHORE_PORT
  SEMAPHORE_PORT=$(cat "$W/port")
}

# cx <event> [tool] [extra JSON]: a Codex-shaped payload, run as codex.json runs it.
S=019f-fwd-1
cx() {
  local j="{\"session_id\":\"$S\",\"turn_id\":\"turn-1\",\"cwd\":\"/home/me/hetzner\",\"hook_event_name\":\"$1\""
  [ "$1" = SessionEnd ] || j="$j,\"model\":\"gpt-6.3-astra\",\"permission_mode\":\"default\""
  [ -n "${2:-}" ] && j="$j,\"tool_name\":\"$2\""
  [ -n "${3:-}" ] && j="$j,$3"
  printf '%s}' "$j" | bash "$SCRIPT" "" codex
}

latest() { local f; f=$(ls "$W/posts" | tail -1); [ -n "$f" ] && cat "$W/posts/$f"; }
posts() { ls "$W/posts" | wc -l | tr -d ' '; }
# sent <session>: its state in the latest report, or "none".
sent() {
  local st
  st=$(latest | awk -v s="$1" '$1 == "session" { cur = $2 } $1 == "state" && cur == s { print $2 }')
  echo "${st:-none}"
}
expect_sent() { eventually "$2 → $1" "[ \"\$(sent $S)\" = $1 ]"; }
alive() { [ -n "$1" ] && kill -0 "$1" 2>/dev/null; }
free_port() { python3 -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])'; }

echo "no tray listening"
export SEMAPHORE_PORT
SEMAPHORE_PORT=$(free_port)
cx SessionStart "" '"source":"startup"'
sleep 0.3
check "no forwarder starts while nothing listens on the port" '[ ! -e "$LOCK" ]'
check "the session is still written locally" '[ "$(cat "$SEMAPHORE_STATE_DIR/$S")" = idle ]'

echo "a session's life"
stub tray.py "$W/posts" "$W/port"
cx UserPromptSubmit;                                            expect_sent orange "prompt submitted"
FPID=$(forwarder)
check "a forwarder took the lock" 'alive "$FPID"'
check "the report names this machine" 'latest | grep -qx "host $HOSTNAME"'
check "and the session's agent and folder" 'latest | grep -qx "agent codex" && latest | grep -qx "cwd /home/me/hetzner"'
cx PreToolUse Bash '"tool_input":{"command":"touch ~/x"}'
cx PermissionRequest Bash '"tool_input":{"command":"touch ~/x"}'; expect_sent red    "approval dialog shown"
cx PostToolUse Bash '"tool_input":{"command":"touch ~/x"}';       expect_sent orange "approved"
printf '%s\n' '{"type":"turn_context","payload":{"turn_id":"turn-1","approvals_reviewer":"auto_review"}}' > "$W/rollout.jsonl"
N=$(posts)
cx PermissionRequest Bash "\"transcript_path\":\"$W/rollout.jsonl\",\"tool_input\":{}"
eventually "report after automatic approval request" '[ "$(posts)" -gt "$N" ]'
expect_sent orange "automatic review stays working on the remote machine"
check "no rollout path or review settings forwarded" '! latest | grep -Eq "rollout|approvals_reviewer|auto_review"'
cx Stop;                                                        expect_sent green  "turn finished"
check "every event reused that one forwarder" '[ "$(forwarder)" = "$FPID" ] && [ "$(pgrep -f "plugin/scripts/forward.sh" | wc -l | tr -d " ")" = 1 ]'

echo "Codex question cards while the turn is running"
SAVED_S=$S
S=01a2a8e5-debd-7263-8042-21a067d55f9c
QUESTION_SESSION=$S
# The running forwarder inherited CODEX_HOME before the first hook.
DAY=$(python3 -c 'import datetime;print(datetime.datetime.fromtimestamp(int("01a2a8e5debd",16)/1000).strftime("%Y/%m/%d"))')
mkdir -p "$CODEX_HOME/sessions/$DAY"
JOURNAL="$CODEX_HOME/sessions/$DAY/rollout-test-$S.jsonl"
record() {
  python3 - "$1" >> "$JOURNAL" <<'PY'
import datetime, json, sys
def add(what, **payload):
    t = datetime.datetime.now(datetime.timezone.utc).isoformat()
    print(json.dumps(dict(timestamp=t, type=what, payload=payload), separators=(",", ":")))
def event(t, **args):
    add("event_msg", type=t, **args)
case = sys.argv[1]
if case in ("default", "plan"):
    event("task_started", turn_id="turn-1", collaboration_mode_kind=case)
    add("turn_context", turn_id="turn-1", approvals_reviewer="auto_review")
elif case in ("ask", "invoke", "items"):
    add("response_item", type="function_call", name="request_user_input_async", call_id="test-private-id",
        arguments=json.dumps({"questions":[{},{}]}))
if case == "items":
    event("item_completed", item=dict(type="AgentMessage", delivery="async", phase="final_answer",
          content=[{"type":"Text","text":"private-card"}], questions=[{"title":"private-card"}]))
elif case == "item-reply":
    replies = [dict(questionItemId=json.dumps(["request_user_input_async","test-private-id",i],separators=(",",":")),
                    answer="private-reply") for i in range(2)]
    body = "<send_user_message_question_reply>\n"+json.dumps(replies)+"\n</send_user_message_question_reply>"
    add("response_item", type="message", role="user", content=[dict(type="input_text", text=body)])
    event("item_completed", item=dict(type="UserMessage",content=[dict(type="Text", text=body)]))
elif case in ("ask", "card"):
    event("agent_message", delivery="async", phase="final_answer", questions=[{"title":"private-card"}])
elif case in ("0","1"):
    key = json.dumps(["request_user_input_async","test-private-id",int(case)], separators=(",", ":"))
    reply = dict(questionItemId=key, answer="private-reply" if case == "0" else "")
    event("user_message", message="<send_user_message_question_reply>\n"+json.dumps([reply])+"\n</send_user_message_question_reply>")
elif case == "progress":
    event("agent_message", phase="final_answer", delivery="async", message="private-update")
elif case == "final":
    event("agent_message", phase="final_answer", message="private-result")
PY
}
record default
cx UserPromptSubmit; expect_sent orange "new remote turn"
cx PermissionRequest Bash
N=$(posts)
eventually "automatic review under older hooks" '[ "$(posts)" -gt "$N" ] && [ "$(sent "$S")" = orange ]'
cx PostToolUse Bash
record invoke
cx PreToolUse request_user_input_async
cx PostToolUse request_user_input_async
N=$(posts)
eventually "no false alert before a card arrives" '[ "$(posts)" -gt "$N" ] && [ "$(sent "$S")" = orange ]'
record card
expect_sent red "Question card arriving after PostToolUse"
record progress
record 0
cx PreToolUse Bash
cx PostToolUse Bash
N=$(posts)
eventually "tool progress and a partial reply keep red" '[ "$(posts)" -gt "$N" ] && [ "$(sent "$S")" = red ]'
record 1
expect_sent orange "last reply without a hook clears red"
cx PreToolUse request_user_input
expect_sent red "a blocking question still wins"
cx PostToolUse request_user_input
expect_sent orange "blocking question answered"
cx Stop; expect_sent green "answered turn finishes under older hooks"
record default
cx UserPromptSubmit
record ask
cx PreToolUse request_user_input_async
cx PostToolUse request_user_input_async
expect_sent red "another turn can ask again"
record final
cx Stop; expect_sent green "ordinary final supersedes the earlier card"
record default
cx UserPromptSubmit
record items
cx PreToolUse request_user_input_async
cx PostToolUse request_user_input_async
expect_sent red "completed AgentMessage item with a Question card"
record item-reply
expect_sent orange "input_text and UserMessage identify the same reply"
cx Stop; expect_sent green "answered card in the thread item format"
record plan
cx UserPromptSubmit
record ask
cx PreToolUse request_user_input_async
cx PostToolUse request_user_input_async
record final
cx Stop
N=$(posts)
eventually "plan can still need an answer after Stop" '[ "$(posts)" -gt "$N" ] && [ "$(sent "$S")" = red ]'
check "no question, answer, ID, cursor or path forwarded" '! grep -Eq "private-|rollout|approvals_reviewer|auto_review|request_user_input|offset|questions" "$W"/posts/[0-9]*'
cx SessionEnd; expect_sent none "remote question session ended"
S=$SAVED_S

echo "heartbeat and housekeeping"
N=$(posts)
sleep 2.5
check "reports keep coming without events (beat 1 s)" '[ "$(posts)" -ge $((N + 2)) ]'
echo devbox > "$SEMAPHORE_STATE_DIR/.name"
eventually "the machine's name comes from .name" 'latest | grep -qx "name devbox"'
bash -c 'exit 0' &
DEAD=$!
wait "$DEAD"
printf 'orange\n' > "$SEMAPHORE_STATE_DIR/019f-dead"
printf 'pid=%s\ncwd=/home/me/old\nagent=codex\n' "$DEAD" > "$SEMAPHORE_STATE_DIR/019f-dead.meta"
echo turn-1 > "$SEMAPHORE_STATE_DIR/019f-dead.review"
eventually "a session whose process died loses its files" '[ ! -e "$SEMAPHORE_STATE_DIR/019f-dead" ] && [ ! -e "$SEMAPHORE_STATE_DIR/019f-dead.meta" ] && [ ! -e "$SEMAPHORE_STATE_DIR/019f-dead.review" ]'
check "and is not reported" '[ "$(sent 019f-dead)" = none ]'

echo "the last session ends"
cx SessionEnd "" '"reason":"other"';                            expect_sent none   "session ended"
eventually "the forwarder exits" '! alive "$FPID" && [ ! -e "$LOCK" ]'

echo "fresh start after the last session closes"
# A manual handoff alone lasts only until the last session closes. The
# installed hook must also start a copy with the question helper next time.
# Use the normal 15s heartbeat so a reply must trigger a faster check.
S=$QUESTION_SESSION
export SEMAPHORE_BEAT=15
record default
cx UserPromptSubmit; expect_sent orange "new turn under a fresh forwarder"
NEW=$(forwarder)
check "the new turn started another forwarder" '[ "$NEW" != "$FPID" ] && alive "$NEW"'
record items
cx PreToolUse request_user_input_async
cx PostToolUse request_user_input_async
expect_sent red "a Question card after a full shutdown"
record item-reply
expect_sent orange "a reply without a new hook clears before the next heartbeat"
cx Stop; expect_sent green "finished after a full shutdown"
cx SessionEnd; expect_sent none "last session closes again"
eventually "the replacement exits cleanly" '! alive "$NEW" && [ ! -e "$LOCK" ]'
S=$SAVED_S

echo "no tray answers"
: > "$W/count"
stub silent.py "$W/port" "$W/count"
export SEMAPHORE_BEAT=2
cx UserPromptSubmit
# state.sh's probe, then the forwarder's first report, which waits 3 s for an
# answer and then backs off for 4 s (two beats), deaf to changes.
eventually "a forwarder tries the port" '[ "$(cat "$W/count" 2>/dev/null)" = 2 ]'
for _ in 1 2 3 4; do cx PreToolUse Read; sleep 1; done
check "it backs off instead of trying again on every change" '[ "$(cat "$W/count")" = 2 ]'
check "and keeps running" 'alive "$(forwarder)"'
kill "$(forwarder)" 2>/dev/null
eventually "it removes its lock when stopped" '[ ! -e "$LOCK" ]'
export SEMAPHORE_BEAT=1

echo "screens"
stub tray.py "$W/posts" "$W/port"
SEMAPHORE_FORWARD=0 cx UserPromptSubmit
sleep 0.3
check "SEMAPHORE_FORWARD=0 never forwards" '[ ! -e "$LOCK" ]'
(unset SEMAPHORE_FORWARD; DISPLAY=:0 cx UserPromptSubmit)
sleep 0.3
check "a machine with a display never forwards" '[ ! -e "$LOCK" ]'
(unset SEMAPHORE_FORWARD DISPLAY WAYLAND_DISPLAY; cx UserPromptSubmit)
sleep 0.5
case $OSTYPE in
  linux*) check "Linux without a display forwards" '[ -e "$LOCK" ]' ;;
  *)      check "$OSTYPE without SEMAPHORE_FORWARD=1 never forwards" '[ ! -e "$LOCK" ]' ;;
esac

echo "updates"
# After an update the forwarder of the old version is still running. The first
# hook of the new version replaces it; a hook of an older version (a session
# from before the update) leaves a newer forwarder alone.
VER=$(sed -n 's/^ *"version": *"\([^"]*\)".*/\1/p' plugin/.claude-plugin/plugin.json)
version() { cat "$LOCK/version" 2>/dev/null; }
forwarders() { pgrep -f "/forward\.sh" | wc -l | tr -d ' '; }
# one_forwarder: unless exactly one forwarder runs, list them, so that a
# failed replacement shows what was left.
one_forwarder() {
  [ "$(forwarders)" = 1 ] && return
  echo "    forwarders running (lock holder: $(forwarder), version: $(version)):"
  pgrep -af "/forward\.sh" | sed 's/^/      /'
}
# detach COMMAND...: run it on its own in the background, as hooks start
# forwarders, so that it is not this script's child when it exits.
detach() { ( "$@" </dev/null >/dev/null 2>&1 & ); }
# by_hand SCRIPT [VERSION]: stop the running forwarder and start SCRIPT as
# the forwarder of VERSION (none: one from before versions were recorded).
by_hand() {
  local want=${2:-}
  [ -z "$(forwarder)" ] || kill "$(forwarder)" 2>/dev/null
  quietly '[ ! -e "$LOCK" ]' || fail "the forwarder before ${want:-the unversioned one} stops"
  detach bash "$1" ${want:+"$want"}
  quietly 'alive "$(forwarder)" && [ "$(version)" = "$want" ]' || fail "a forwarder of ${want:-no version} starts"
  FPID=$(forwarder)
}

[ -z "$(forwarder)" ] || kill "$(forwarder)" 2>/dev/null
quietly '[ ! -e "$LOCK" ]'
cx UserPromptSubmit
eventually "a hook's forwarder records the plugin's version ($VER)" 'alive "$(forwarder)" && [ "$(version)" = "$VER" ]'
FPID=$(forwarder)
cx PreToolUse Read
sleep 0.5
check "and the next hook keeps it" '[ "$(forwarder)" = "$FPID" ] && alive "$FPID"'

by_hand plugin/scripts/forward.sh
check "a forwarder from before versions were recorded has none" '[ ! -e "$LOCK/version" ]'
OLD=$FPID
cx PreToolUse Read &
A=$!
cx PostToolUse Read &
wait "$A" "$!"
# retire() gives the old forwarder up to 6 s (TERM, then KILL at 5 s), so
# these wait longer than that, as the stuck forwarder's test below does.
eventually "two hooks at once replace it with one forwarder of $VER" \
  '! alive "$OLD" && alive "$(forwarder)" && [ "$(version)" = "$VER" ] && [ "$(forwarders)" = 1 ]' 90
one_forwarder
cx Stop;                                                        expect_sent green  "which reports"

# Another copy of the plugin, at a version whose numbers sort differently
# as text, as another agent keeps its own copy.
COPY=$W/copy/scripts
mkdir -p "$COPY" "$W/copy/.claude-plugin"
cp plugin/scripts/state.sh plugin/scripts/forward.sh "$COPY/"
printf '{\n  "name": "semaphore",\n  "version": "0.10.0"\n}\n' > "$W/copy/.claude-plugin/plugin.json"
by_hand "$COPY/forward.sh" 0.9.12
SCRIPT=$COPY/state.sh cx PreToolUse Read
eventually "a hook of 0.10.0 replaces a forwarder of 0.9.12" \
  '! alive "$FPID" && alive "$(forwarder)" && [ "$(version)" = 0.10.0 ] && [ "$(forwarders)" = 1 ]' 90
one_forwarder
by_hand "$COPY/forward.sh" 0.10.1
SCRIPT=$COPY/state.sh cx PreToolUse Read
cx PostToolUse Read
sleep 0.5
check "hooks of 0.10.0 and $VER leave a forwarder of 0.10.1 alone" '[ "$(forwarder)" = "$FPID" ] && alive "$FPID"'
bash plugin/scripts/forward.sh "$VER" "$DEAD" </dev/null >/dev/null 2>&1 &
X=$!
eventually "a forwarder sent to replace one that holds no lock leaves" '! alive "$X"'
check "and the running one stays" '[ "$(forwarder)" = "$FPID" ] && alive "$FPID"'

# On Ubuntu 26.04 two racing mkdir calls can both return success. Simulate
# the second returning after the first has already published its pid.
mkdir "$W/racy"
cat > "$W/racy/mkdir" <<'MKDIR'
#!/bin/bash
if [ "$1" = "$SEMAPHORE_STATE_DIR/.forward" ] && [ -d "$1" ]; then exit 0; fi
exec /bin/mkdir "$@"
MKDIR
chmod +x "$W/racy/mkdir"
PATH="$W/racy:$PATH" bash plugin/scripts/forward.sh "$VER" &
X=$!
eventually "a second successful mkdir cannot start a second reporter" '! alive "$X"'
check "the first reporter keeps its pid, version and pipe" \
  '[ "$(forwarder)" = "$FPID" ] && [ "$(version)" = 0.10.1 ] && [ -p "$LOCK/poke" ]'
if alive "$X"; then kill "$X"; wait "$X"; fi

kill "$FPID" 2>/dev/null
quietly '[ ! -e "$LOCK" ]'

# Pause the first replacement just before it would delete a dead lock.
# A second replacement used to start here and then lose its new lock to
# the first one, leaving two processes reporting the same sessions.
mkdir "$W/slow" "$LOCK"
echo "$DEAD" > "$LOCK/pid"
cat > "$W/slow/rm" <<'SLOW'
#!/bin/bash
if [ "$1" = -rf ] && [ "$2" = "$SEMAPHORE_STATE_DIR/.forward" ]; then
  : > "$SEMAPHORE_STATE_DIR/.paused"
  for i in {1..100}; do [ -f "$SEMAPHORE_STATE_DIR/.go" ] && break; sleep 0.1; done
fi
exec /bin/rm "$@"
SLOW
chmod +x "$W/slow/rm"
PATH="$W/slow:$PATH" bash plugin/scripts/forward.sh "$VER" &
A=$!
eventually "first replacement is clearing the dead lock" '[ -e "$SEMAPHORE_STATE_DIR/.paused" ]'
bash plugin/scripts/forward.sh "$VER" &
B=$!
quietly '! alive "$B" || [ "$(forwarder)" = "$B" ]'
: > "$SEMAPHORE_STATE_DIR/.go"
# The PID is visible before forward.sh installs its EXIT trap. Wait for
# the pipe created after that trap before testing a graceful shutdown.
eventually "only the process that claimed the dead lock starts" \
  '[ "$(forwarder)" = "$A" ] && alive "$A" && ! alive "$B" && [ -p "$LOCK/poke" ]'
kill "$A" "$B" 2>/dev/null
wait "$A" "$B" 2>/dev/null
eventually "the replacement releases the lock" '[ ! -e "$LOCK" ]'

# A crash before writing the pid (or during cleanup) must be recoverable.
mkdir "$LOCK"
touch -t 200001010000 "$LOCK"
cx PreToolUse Read
eventually "a stale lock without a pid is reclaimed" 'alive "$(forwarder)" && [ -p "$LOCK/poke" ]'
kill "$(forwarder)" 2>/dev/null
quietly '[ ! -e "$LOCK" ]'

# An old forwarder that does not stop on TERM, as one in a long sleep.
rm -f "$W/stuck.pid"
detach bash -c 'trap "" TERM; echo $$ > "$0"; exec sleep 60' "$W/stuck.pid"
quietly '[ -s "$W/stuck.pid" ]'
STUCK=$(cat "$W/stuck.pid")
KILL="$KILL $STUCK"
mkdir "$LOCK" && cp "$W/stuck.pid" "$LOCK/pid"
cx PreToolUse Read
eventually "one that ignores TERM is killed after 5 s and replaced" \
  '! alive "$STUCK" && alive "$(forwarder)" && [ "$(version)" = "$VER" ]' 90

echo "editor windows"
# An editor window that works on this machine (VS Code's Remote-SSH) runs an
# extension host here, which the editor's server logs with the window's
# connection. The agent's panel runs as its child; the window's integrated
# terminals get the socket of its git extension, which listens there.
if [ ! -r /proc/self/stat ]; then
  echo "  skip  no /proc on $OSTYPE: sessions go out without a window"
else
  # node.py --type=ROLE SOCKET PIDFILE: a process of the editor's server
  # that listens on SOCKET and runs one child (for the extension host: the
  # agent in its panel), whose pid goes to PIDFILE.
  cat > "$W/node.py" <<'EOF'
import os, socket, subprocess, sys, time
sock, pidfile = sys.argv[2], sys.argv[3]
s = socket.socket(socket.AF_UNIX)
s.bind(sock)
s.listen(1)
child = subprocess.Popen(["sleep", "300"])
with open(pidfile + ".tmp", "w") as f:
    f.write(str(child.pid))
os.rename(pidfile + ".tmp", pidfile)
time.sleep(300)
EOF
  # spawn.py PIDFILE pty|bare [NAME=VALUE...] [-- COMMAND...]: runs COMMAND
  # (default: sleep) on a terminal of its own or on none, with only the
  # editor and tmux variables given, and writes its pid to PIDFILE.
  cat > "$W/spawn.py" <<'EOF'
import os, sys
pidfile, mode, args = sys.argv[1], sys.argv[2], sys.argv[3:]
cmd = ["sleep", "300"]
if "--" in args:
    i = args.index("--")
    args, cmd = args[:i], args[i + 1:]
env = {k: v for k, v in os.environ.items()
       if k not in ("TERM_PROGRAM", "VSCODE_IPC_HOOK_CLI", "VSCODE_GIT_IPC_HANDLE", "TMUX", "TMUX_PANE")}
env.update(a.split("=", 1) for a in args)
# Until it execs, the child still has this script's environment: hand out
# its pid only once the exec has closed the pipe's close-on-exec write end.
r, w = os.pipe()
pid, fd = os.forkpty() if mode == "pty" else (os.fork(), None)
if pid == 0:
    os.close(r)
    if fd is None:
        os.setsid()
    os.execvpe(cmd[0], cmd, env)
os.close(w)
os.read(r, 1)
os.close(r)
with open(pidfile + ".tmp", "w") as f:
    f.write(str(pid))
os.rename(pidfile + ".tmp", pidfile)
try:  # keep its terminal open, and drained, while it runs
    while fd is not None and os.read(fd, 65536):
        pass
except OSError:
    pass
os.waitpid(pid, 0)
EOF
  # spawn NAME pty|bare [...]: as spawn.py; the program's pid in PID.
  spawn() {
    python3 "$W/spawn.py" "$W/$1.pid" "${@:2}" &
    KILL="$KILL $!"
    for _ in $(seq 1 50); do [ -s "$W/$1.pid" ] && break; sleep 0.1; done
    PID=$(cat "$W/$1.pid")
    KILL="$KILL $PID"
  }
  # session ID PID: what state.sh writes for a session of that process.
  session() {
    printf 'orange\n' > "$SEMAPHORE_STATE_DIR/$1"
    printf 'pid=%s\ncwd=/home/me/%s\nagent=codex\n' "$2" "$1" > "$SEMAPHORE_STATE_DIR/$1.meta"
  }
  # field SESSION KEY: that field of the session in the latest report, all of
  # it after the key.
  field() { latest | awk -v s="$1" -v k="$2" '$1 == "session" { cur = $2 } $1 == k && cur == s { sub(/^[^ ]* /, ""); print }'; }

  python3 "$W/node.py" --type=extensionHost "$W/git.sock" "$W/panel.pid" &
  EXT=$!
  # The server, which gives each terminal a socket of its own.
  python3 "$W/node.py" --type=server "$W/cli.sock" "$W/server.pid" &
  KILL="$KILL $EXT $!"
  for _ in $(seq 1 50); do [ -s "$W/panel.pid" ] && [ -s "$W/server.pid" ] && break; sleep 0.1; done
  PANEL=$(cat "$W/panel.pid")
  KILL="$KILL $PANEL $(cat "$W/server.pid")"
  bash -c 'exit 0' &
  GONE=$!
  wait "$GONE"
  LOGS=$W/home/.vscode-server/data/logs
  mkdir -p "$LOGS/20261201T090000" "$LOGS/20261224T121134"
  # An older server run that had the same pid (reused since), a window
  # closed since, and a pid that is no extension host.
  printf '%s\n' \
    "2026-12-01 09:00:01.000 [info] [<unknown>][00000001][ExtensionHostConnection] <$EXT> Launched Extension Host Process." \
    > "$LOGS/20261201T090000/remoteagent.log"
  printf '%s\n' \
    "2026-12-24 12:11:34.066 [info] [<unknown>][fd88b6e6][ExtensionHostConnection] New connection established." \
    "2026-12-24 12:11:34.081 [info] [<unknown>][fd88b6e6][ExtensionHostConnection] <$EXT> Launched Extension Host Process." \
    "2026-12-24 12:12:00.000 [info] [<unknown>][0badc0de][ExtensionHostConnection] <$GONE> Launched Extension Host Process." \
    "2026-12-24 12:13:00.000 [info] [<unknown>][5ee0f00d][ExtensionHostConnection] <$PANEL> Launched Extension Host Process." \
    > "$LOGS/20261224T121134/remoteagent.log"

  VS="TERM_PROGRAM=vscode VSCODE_IPC_HOOK_CLI=$W/cli.sock"
  session 019f-panel "$PANEL"
  spawn term pty $VS VSCODE_GIT_IPC_HANDLE="$W/git.sock";      session 019f-term "$PID"
  spawn reloaded pty $VS VSCODE_GIT_IPC_HANDLE="$W/gone.sock"; session 019f-reloaded "$PID"
  spawn xterm pty TERM_PROGRAM=xterm;                          session 019f-xterm "$PID"
  spawn bare bare $VS VSCODE_GIT_IPC_HANDLE="$W/git.sock";     session 019f-bare "$PID"

  # The forwarder reads the editor's logs under HOME as it was when it started.
  # Stop every forwarder, not only the lock's: a stray one would keep sending
  # reports without those logs, and the latest report could be its.
  pkill -f "/forward\.sh" 2>/dev/null
  eventually "the forwarders from before stop" '[ ! -e "$LOCK" ] && [ "$(forwarders)" = 0 ]'
  HOME=$W/home cx UserPromptSubmit
  eventually "the report lists the windows whose extension host runs" 'latest | grep -qx "windows fd88b6e6"'
  check "a session that an extension host runs shows in that window's panel" \
    '[ "$(field 019f-panel via)" = panel ] && [ "$(field 019f-panel window)" = fd88b6e6 ]'
  check "one in that window's integrated terminal shows there" \
    '[ "$(field 019f-term via)" = terminal ] && [ "$(field 019f-term window)" = fd88b6e6 ]'
  check "one in a terminal of a window reloaded since: a terminal, window unknown" \
    '[ "$(field 019f-reloaded via)" = terminal ] && [ -z "$(field 019f-reloaded window)" ]'
  check "one in another terminal app is in no window" '[ -z "$(field 019f-xterm via)$(field 019f-xterm window)" ]'
  check "nor is one without a terminal" '[ -z "$(field 019f-bare via)$(field 019f-bare window)" ]'

  if command -v tmux > /dev/null; then
    env -u TMUX tmux -S "$W/tmux.sock" -f /dev/null new-session -d -s work 'sleep 300'
    session 019f-tmux "$(tmux -S "$W/tmux.sock" display-message -p -t work '#{pane_pid}')"
    eventually "a session in tmux is reported" '[ "$(sent 019f-tmux)" = orange ]'
    check "in no window while no editor's terminal shows it" '[ -z "$(field 019f-tmux via)" ]'
    spawn client pty TERM=xterm-256color $VS VSCODE_GIT_IPC_HANDLE="$W/git.sock" \
      -- tmux -S "$W/tmux.sock" attach -t work
    eventually "it shows in the window whose terminal attaches to it" \
      '[ "$(field 019f-tmux via)" = terminal ] && [ "$(field 019f-tmux window)" = fd88b6e6 ]'
  else
    echo "  skip  no tmux"
  fi

  # A log that names one extension host makes its line the last one the
  # lookup reads, where stray text would cling to the connection.
  rm -rf "$LOGS/20261201T090000"
  printf '%s\n' \
    "2026-12-24 12:11:34.081 [info] [<unknown>][fd88b6e6][ExtensionHostConnection] <$EXT> Launched Extension Host Process." \
    > "$LOGS/20261224T121134/remoteagent.log"
  kill "$(forwarder)" 2>/dev/null
  eventually "the forwarder stops again" '[ ! -e "$LOCK" ]'
  HOME=$W/home cx UserPromptSubmit
  eventually "a log that names one window: the report lists exactly it" 'latest | grep -qx "windows fd88b6e6"'
  check "and every session in it names exactly that window" \
    '[ -n "$(latest | grep "^window ")" ] && [ -z "$(latest | grep "^window " | grep -vx "window fd88b6e6")" ]'
fi

echo
[ "$FAILS" = 0 ] && echo "all passed" || { echo "$FAILS failed"; exit 1; }
