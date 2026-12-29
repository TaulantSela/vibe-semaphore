package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func repliesMatch(r io.Reader, stop time.Time) bool {
	var q questionTurn
	n, err := q.read(r)
	return err == nil && n > 0 && q.finishedAt(stop)
}

func questionEvent(kind string, payload map[string]any) string {
	raw, _ := json.Marshal(map[string]any{"timestamp": now.Add(-time.Second), "type": kind, "payload": payload})
	// Codex writes literal angle brackets in the JSONL.
	return strings.NewReplacer(`\u003c`, "<", `\u003e`, ">").Replace(string(raw)) + "\n"
}

func ask(call string, n int) string {
	args, _ := json.Marshal(map[string]any{"questions": make([]struct{}, n)})
	return questionEvent("response_item", map[string]any{"type": "function_call", "name": questionTool, "arguments": string(args), "call_id": call})
}

func answer(call string, n int) string {
	key, _ := json.Marshal([]any{questionTool, call, n})
	items, _ := json.Marshal([]map[string]string{{"questionItemId": string(key), "answer": "Yes"}})
	return questionEvent("event_msg", map[string]any{"type": "user_message", "message": replyStart + "\n" + string(items) + "\n" + replyEnd})
}

func TestQuestionRepliesDuringTurn(t *testing.T) {
	start := questionEvent("event_msg", map[string]any{"type": "task_started", "turn_id": "turn"})
	regular := questionEvent("event_msg", map[string]any{"type": "task_started", "turn_id": "turn", "collaboration_mode_kind": "default"})
	plan := strings.Replace(regular, "default", "plan", 1)
	call := ask("abc", 1)
	reply := answer("abc", 0)
	final := questionEvent("event_msg", map[string]any{"type": "agent_message", "phase": "final_answer", "message": "All done."})
	card := questionEvent("event_msg", map[string]any{"type": "agent_message", "phase": "final_answer", "message": "Please choose.", "delivery": "async", "questions": []string{"Choose"}})
	notice := questionEvent("event_msg", map[string]any{"type": "agent_message", "phase": "final_answer", "message": "Still working.", "delivery": "async"})
	complete := questionEvent("event_msg", map[string]any{"type": "task_complete", "turn_id": "turn"})
	for _, tc := range []struct {
		name, events string
		want         bool
	}{
		{"unanswered", start + call, false},
		{"editor finished after older question", regular + call + card + final + complete, true},
		{"plain final before completion record", regular + call + card + final, true},
		{"plan still waiting", plan + call + card + final + complete, false},
		{"unknown mode", start + call + final + complete, false},
		{"question is the last card", regular + call + card + complete, false},
		{"async notice", regular + call + card + notice + complete, false},
		{"question after final", regular + call + final + ask("next", 1) + complete, false},
		{"no task match", regular + call + final + strings.Replace(complete, `"turn_id":"turn"`, `"turn_id":"other"`, 1), false},
		{"older final", regular + call + strings.Replace(final, now.Add(-time.Second).Format(time.RFC3339), now.Add(-time.Minute).Format(time.RFC3339), 1) + complete, false},
		{"answered", start + call + reply, true},
		{"complete", start + call + reply + complete, true},
		{"other call", start + call + answer("abcd", 0), false},
		{"previous turn", start + call + reply + start + ask("next", 1), false},
		{"incomplete batch", start + ask("abc", 2) + reply + reply, false},
		{"complete batch", start + ask("abc", 2) + reply + answer("abc", 1), true},
		{"another unanswered", start + call + ask("def", 1) + reply, false},
		{"out of order answers", start + call + ask("def", 1) + answer("def", 0) + reply, true},
		{"assistant output", start + call + strings.Replace(reply, "user_message", "agent_message", 1), false},
		{"missing turn", call + reply, false},
		{"late reply", start + call + strings.Replace(reply, now.Add(-time.Second).Format(time.RFC3339), now.Add(time.Second).Format(time.RFC3339), 1), false},
		{"malformed", start + call + reply + strings.TrimSuffix(ask("def", 1), "}\n") + "\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := repliesMatch(strings.NewReader(tc.events), now); got != tc.want {
				t.Fatalf("matched=%t, want %t", got, tc.want)
			}
		})
	}
}

func TestLateFinalRecordClearsOnlyTheStaleStop(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)
	ms, _ := strconv.ParseInt(thread[:8]+thread[9:13], 16, 64)
	path := filepath.Join(dir, "sessions", time.UnixMilli(ms).Format("2006/01/02"), "rollout-test-"+thread+".jsonl")
	start := questionEvent("event_msg", map[string]any{"type": "task_started", "turn_id": "turn", "collaboration_mode_kind": "default"})
	writeFile(t, path, start+ask("abc", 1))
	h := hookFile{mtime: now, pid: os.Getpid(), state: stRed, agent: agentCodex}
	tr := tracker{}
	check := func(want string) {
		t.Helper()
		hooks := map[string]hookFile{thread: h}
		tr.checkReviews(hooks, dir)
		if got := hooks[thread].state; got != want {
			t.Fatalf("got %s, want %s", got, want)
		}
	}
	check(stRed)
	final := questionEvent("event_msg", map[string]any{"type": "agent_message", "phase": "final_answer", "message": "Done"})
	writeFile(t, path, start+ask("abc", 1)+final)
	if err := os.Chtimes(path, now, now); err != nil {
		t.Fatal(err)
	}
	check(stGreen)
	writeFile(t, filepath.Join(dir, thread+".pending"), "main request_user_input\n")
	check(stRed)
}

func TestAnsweredStopNeverHidesALiveQuestion(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)
	ms, _ := strconv.ParseInt(thread[:8]+thread[9:13], 16, 64)
	path := filepath.Join(dir, "sessions", time.UnixMilli(ms).Format("2006/01/02"), "rollout-test-"+thread+".jsonl")
	start := questionEvent("event_msg", map[string]any{"type": "task_started", "turn_id": "turn"})
	writeFile(t, path, start+ask("abc", 1)+answer("abc", 0))
	h := hookFile{mtime: now, pid: os.Getpid(), state: stRed, agent: agentCodex}
	tr := tracker{}
	check := func(want string) {
		t.Helper()
		hooks := map[string]hookFile{thread: h}
		tr.checkReviews(hooks, dir)
		if hooks[thread].state != want {
			t.Errorf("got %s, want %s", hooks[thread].state, want)
		}
	}
	check(stGreen)
	h.reviewerChecked = true
	check(stGreen)
	writeFile(t, filepath.Join(dir, thread+".pending"), "main request_user_input\n")
	check(stRed)
}

func TestCompletedThreadItemFormat(t *testing.T) {
	// A Remote SSH window may use a different Codex version from the Mac.
	// Both an ordinary final message and the question itself have phase=final_answer.
	start := questionEvent("event_msg", map[string]any{"type": "task_started", "turn_id": "turn", "collaboration_mode_kind": "default"})
	item := func(body map[string]any) string {
		return questionEvent("event_msg", map[string]any{"type": "item_completed", "item": body})
	}
	content := func(txt string) []map[string]string { return []map[string]string{{"type": "input_text", "text": txt}} }
	card := item(map[string]any{"type": "AgentMessage", "phase": "final_answer", "delivery": "async", "questions": []string{"Choose"}, "content": content("Question")})
	final := item(map[string]any{"type": "AgentMessage", "phase": "final_answer", "content": content("All done")})
	var q questionTurn
	read := func(events string, waiting, finished bool) {
		t.Helper()
		_, err := q.read(strings.NewReader(events))
		if err != nil || q.waiting() != waiting || q.finishedAt(now) != finished {
			t.Fatalf("waiting=%v finished=%v err=%v", q.waiting(), q.finishedAt(now), err)
		}
	}
	read(start+ask("c", 1), false, false)
	read(card, true, false)
	key, _ := json.Marshal([]any{questionTool, "c", 0})
	reply, _ := json.Marshal(map[string]string{"questionItemId": string(key), "answer": "yes"})
	parts := content(replyStart + "\n" + string(reply) + "\n" + replyEnd)
	read(questionEvent("response_item", map[string]any{"type": "message", "role": "assistant", "content": parts}), true, false)
	read(questionEvent("response_item", map[string]any{"type": "message", "role": "user", "content": parts}), false, true)
	read(item(map[string]any{"type": "UserMessage", "content": parts}), false, true)
	read(start+ask("c", 1)+card, true, false)
	read(item(map[string]any{"type": "UserMessage", "content": parts}), false, true)
	read(start+ask("next", 1)+card, true, false)
	read(final, false, true)
}

func TestQuestionWhileWorking(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)
	ms, _ := strconv.ParseInt(thread[:8]+thread[9:13], 16, 64)
	path := filepath.Join(dir, "sessions", time.UnixMilli(ms).Format("2006/01/02"), "rollout-test-"+thread+".jsonl")
	start := questionEvent("event_msg", map[string]any{"type": "task_started", "turn_id": "turn", "collaboration_mode_kind": "default"})
	card := questionEvent("event_msg", map[string]any{"type": "agent_message", "phase": "final_answer", "delivery": "async", "questions": []string{"Choose"}})
	notice := questionEvent("event_msg", map[string]any{"type": "agent_message", "phase": "final_answer", "delivery": "async", "message": "Progress"})
	final := questionEvent("event_msg", map[string]any{"type": "agent_message", "phase": "final_answer", "message": "Finished"})
	h := hookFile{mtime: now, pid: os.Getpid(), state: stOrange, agent: agentCodex}
	tr := tracker{}
	check := func(want string) {
		t.Helper()
		hooks := map[string]hookFile{thread: h}
		tr.checkReviews(hooks, dir)
		if got := hooks[thread].state; got != want {
			t.Fatalf("got %s, want %s", got, want)
		}
	}
	appendLog := func(events string) {
		t.Helper()
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal(err)
		}
		_, err = f.WriteString(events)
		if closeErr := f.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	check(stOrange) // no session file yet
	writeFile(t, path, start+ask("abc", 2))
	check(stOrange) // invocation alone doesn't guarantee a card
	appendLog(card[:len(card)/2])
	check(stOrange)
	appendLog(card[len(card)/2:])
	check(stRed) // no .asked file necessary
	h.mtime = h.mtime.Add(time.Second)
	appendLog(notice + answer("other", 0) + answer("abc", 1))
	check(stRed) // tool progress and partial replies cannot mask a question
	appendLog(answer("abc", 0))
	check(stOrange) // no hook is fired for an answer while working
	appendLog(ask("new", 1) + card)
	check(stRed)
	skip := strings.NewReplacer("\n[{", "\n{", "}]\n", "}\n", `"answer":"Yes"`, `"answer":""`).Replace(answer("new", 0))
	appendLog(skip)
	check(stOrange)
	appendLog(ask("newer", 1) + card)
	check(stRed)
	appendLog(final)
	check(stOrange)
	appendLog(start + ask("last", 1) + card)
	check(stRed)
	appendLog(questionEvent("event_msg", map[string]any{"type": "turn_aborted"}))
	check(stOrange)
	writeFile(t, path, start+ask("restart", 1)+card)
	check(stRed)
	writeFile(t, path, start)
	check(stOrange) // truncated file
	tr.checkReviews(nil, dir)
	if len(tr.reviews) != 0 {
		t.Fatal("cached log outlived its session")
	}
}
