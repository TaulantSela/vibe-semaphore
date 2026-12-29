"""Check Codex question IDs on a headless host. Only the color leaves it.

forward.sh passes this row's previous cursor on stdin. We keep only offsets,
IDs, timestamps and flags in the forwarder's memory. No copied chat files.
"""
import datetime
import json
import os
import re
import sys
from pathlib import Path

LIMIT = 32 << 20
TOOL = "request_user_input_async"
START = "<send_user_message_question_reply>"
END = "</send_user_message_question_reply>"
EVENTS = (b'"task_started"', b'"task_complete"', b'"turn_aborted"', b'"agent_message"',
          b'"AgentMessage"', b'"turn_context"', b'"request_user_input_async"', b'send_user_message_question_reply')


def record(q, event):
    kind = event["type"]
    p = event["payload"]
    t = p.get("type")
    # Codex also writes the same UI events as completed thread items.
    # A reply can arrive twice (input_text and UserMessage). Matching
    # question IDs makes that harmless, including for a partial batch.
    if kind == "event_msg" and t == "item_completed":
        p = p["item"]
        t = {"AgentMessage": "agent_message", "UserMessage": "user_message"}.get(p.get("type"))
    elif kind == "response_item" and t == "message" and p.get("role") == "user":
        kind, t = "event_msg", "user_message"
    if kind == "event_msg" and t in ("agent_message", "user_message") and p.get("content"):
        p = dict(p, message=p["content"][0].get("text", ""))
    at = datetime.datetime.fromisoformat(event["timestamp"].replace("Z", "+00:00")).timestamp()
    if kind == "turn_context" and p.get("turn_id") == q.get("turn") and q.get("turn"):
        q["auto"] = p.get("approvals_reviewer") in ("auto_review", "guardian_subagent")
    elif kind == "response_item" and t == "function_call" and p.get("name") == TOOL:
        questions = json.loads(p["arguments"])["questions"]
        if not p.get("call_id") or not isinstance(questions, list) or not questions:
            q["invalid"] = True
            return
        if not q.get("pending"):
            q.update(pending={}, card=False)
        for i in range(len(questions)):
            key = json.dumps([TOOL, p["call_id"], i], separators=(",", ":"))
            q["pending"][key] = True
        q.update(asked=at, final=0)
    elif kind == "event_msg":
        if t == "task_started":
            q.clear()
            q.update(turn=p.get("turn_id"), normal=p.get("collaboration_mode_kind") == "default")
        elif t == "turn_aborted":
            q.clear()
        elif t == "task_complete":
            q["complete"] = at
            if p.get("turn_id") != q.get("turn"):
                q["invalid"] = True
        elif t == "agent_message":
            if p.get("questions"):
                q["card"] = True
            elif q.get("normal") and p.get("phase") == "final_answer" and not p.get("delivery") and p.get("message"):
                q["final"] = at
        elif t == "user_message" and p.get("message", "").startswith(START):
            msg = p["message"].strip()
            if not msg.endswith(END):
                q["invalid"] = True
                return
            replies = json.loads(msg[len(START):-len(END)])
            for reply in [replies] if isinstance(replies, dict) else replies:
                if isinstance(reply.get("answer"), str) and q.get("pending", {}).pop(reply.get("questionItemId"), None):
                    q["answered"] = at


def scan(path, cursor):
    with path.open("rb") as f:
        s = os.fstat(f.fileno())
        if cursor.get("file") == [s.st_dev, s.st_ino] and cursor.get("size") == s.st_size and cursor.get("modified") == s.st_mtime_ns:
            return cursor
        q, offset = {}, max(0, s.st_size - LIMIT)
        if cursor.get("file") == [s.st_dev, s.st_ino] and cursor["size"] < s.st_size and cursor["offset"] >= offset:
            q, offset = cursor["turn"], cursor["offset"]
        f.seek(offset)
        while offset < s.st_size:
            line = f.readline(s.st_size - offset)
            if not line.endswith(b"\n"):
                break
            offset += len(line)
            if not any(token in line for token in EVENTS):
                continue
            try:
                record(q, json.loads(line))
            except (ValueError, KeyError, TypeError, AttributeError):
                q["invalid"] = True
        return dict(file=[s.st_dev, s.st_ino], size=s.st_size, modified=s.st_mtime_ns, offset=offset, turn=q)


def status(hook, state, q):
    pending = hook.with_suffix(".pending")
    if state == "red" and pending.exists():
        # An older hook can report automatic command reviews as red.
        if not q.get("auto") or q.get("complete") or q.get("invalid"):
            return state
        tools = pending.read_text().splitlines()
        if not tools or not all(re.fullmatch(r"main (Bash|apply_patch|mcp__.*)", line) for line in tools):
            return state
        state = "orange"
    if state == "orange":
        if q.get("card") and q.get("pending") and not q.get("final") and not q.get("complete"):
            return "red"
        return state
    stop = hook.stat().st_mtime
    if q.get("turn") and not q.get("invalid") and 0 < q.get("asked", 0) <= stop:
        if not q.get("complete") or -1 <= q["complete"] - stop <= 10:
            if (not q.get("pending") and q.get("answered", 0) <= stop) or abs(q.get("final", 0) - stop) <= 10:
                return "green"
    return state


def main(hook, state):
    sid = hook.name
    if not re.fullmatch(r"[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[0-9a-f]{4}-[0-9a-f]{12}", sid, re.I):
        return
    home = Path(os.environ.get("CODEX_HOME") or Path.home() / ".codex")
    when = datetime.datetime.fromtimestamp(int(sid[:8] + sid[9:13], 16) / 1000)
    files = list((home / "sessions" / when.strftime("%Y/%m/%d")).glob("rollout-*-" + sid + ".jsonl"))
    if len(files) != 1 or not files[0].is_file():
        return
    cursor = json.loads(sys.stdin.readline().strip() or "{}")
    cursor = scan(files[0], cursor if cursor.get("id") == sid else {})
    cursor["id"] = sid
    print(status(hook, state, cursor["turn"]), json.dumps(cursor, separators=(",", ":")))


if __name__ == "__main__":
    main(Path(sys.argv[1]), sys.argv[2])
