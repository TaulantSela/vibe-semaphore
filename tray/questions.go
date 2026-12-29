package main

// The asynchronous question tool returns as soon as it posts a question.
// Its PostToolUse is not an answer. In a default-mode editor turn an
// ordinary final answer can also replace an earlier asynchronous question.
// A plan-mode question can remain on screen after Stop.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func questionFile(id string) string {
	home := codexHome()
	if home == "" || !threadIDRe.MatchString(id) || id[14] != '7' {
		return ""
	}
	// The first 48 bits of a Codex UUIDv7 are its creation time in ms.
	// Look only in that day's session directory, never scan chat history.
	ms, _ := strconv.ParseInt(id[:8]+id[9:13], 16, 64)
	day := time.UnixMilli(ms).Format("2006/01/02")
	files, _ := filepath.Glob(filepath.Join(home, "sessions", day, "rollout-*-"+id+".jsonl"))
	if len(files) != 1 {
		return ""
	}
	return files[0]
}

// Follow just the active hook sessions, even if a resume cleared their
// .asked marker. Cache offsets and question IDs, never messages or answers.
type questionLog struct {
	file   string
	info   os.FileInfo
	offset int64
	questionTurn
}

type questionTurn struct {
	id                                string
	normal, card, invalid             bool
	asked, answered, final, completed time.Time
	pending                           map[string]bool
}

func (q *questionLog) update(id string) bool {
	if q.file == "" {
		q.file = questionFile(id)
	}
	info, err := os.Stat(q.file)
	if err != nil || !info.Mode().IsRegular() {
		q.file = ""
		return false
	}
	if q.info != nil && os.SameFile(info, q.info) && info.Size() == q.info.Size() && info.ModTime().Equal(q.info.ModTime()) {
		return true
	}
	f, err := os.Open(q.file)
	if err != nil {
		return false
	}
	defer f.Close()
	// Read at most the last 32 MiB on first contact. Thereafter consume
	// only new complete JSONL records, even during a very long turn.
	const limit = 32 << 20
	if q.info == nil || !os.SameFile(info, q.info) || info.Size() <= q.info.Size() || info.Size()-q.offset > limit {
		q.questionTurn = questionTurn{}
		q.offset = max(0, info.Size()-limit)
	}
	n, err := q.read(io.NewSectionReader(f, q.offset, info.Size()-q.offset))
	if err != nil {
		q.info = nil
		return false
	}
	q.offset += n
	q.info = info
	return true
}

const questionTool = "request_user_input_async"
const replyStart = "<send_user_message_question_reply>"
const replyEnd = "</send_user_message_question_reply>"

func (q *questionTurn) waiting() bool {
	return q.card && len(q.pending) > 0 && q.final.IsZero() && q.completed.IsZero()
}

func (q *questionTurn) finishedAt(stop time.Time) bool {
	if q.id == "" || q.invalid || q.asked.IsZero() || q.asked.After(stop) {
		return false
	}
	if !q.completed.IsZero() && (q.completed.Before(stop.Add(-time.Second)) || q.completed.After(stop.Add(10*time.Second))) {
		return false
	}
	return (len(q.pending) == 0 && !q.answered.After(stop)) || (!q.final.IsZero() && q.final.Sub(stop).Abs() <= 10*time.Second)
}

func (q *questionTurn) read(r io.Reader) (int64, error) {
	var n int64
	reader := bufio.NewReaderSize(r, 64<<10)
	for {
		line, err := reader.ReadBytes('\n')
		if err == io.EOF {
			return n, nil // a partial line is retried on the next append
		}
		if err != nil {
			return n, err
		}
		n += int64(len(line))
		if !bytes.Contains(line, []byte(`"task_started"`)) &&
			!bytes.Contains(line, []byte(`"task_complete"`)) &&
			!bytes.Contains(line, []byte(`"turn_aborted"`)) &&
			!bytes.Contains(line, []byte(`"agent_message"`)) &&
			!bytes.Contains(line, []byte(`"AgentMessage"`)) &&
			!bytes.Contains(line, []byte(`"request_user_input_async"`)) &&
			!bytes.Contains(line, []byte("send_user_message_question_reply")) {
			continue
		}
		q.record(line)
	}
}

type questionMessage struct {
	Type, Role, Message, Phase, Delivery string
	Questions                            []json.RawMessage
	Content                              json.RawMessage
}

func (q *questionTurn) record(line []byte) {
	var e struct {
		Timestamp time.Time
		Type      string
		Payload   struct {
			questionMessage
			Item            questionMessage
			Name, Arguments string
			Mode            string `json:"collaboration_mode_kind"`
			Turn            string `json:"turn_id"`
			Call            string `json:"call_id"`
		}
	}
	if json.Unmarshal(line, &e) != nil || e.Timestamp.IsZero() {
		q.invalid = true
		return
	}
	p := e.Payload
	// Some Codex versions log completed thread items instead of plain
	// agent_message and user_message events. A reply can be recorded in
	// both forms. Removing the same question ID twice is harmless.
	if e.Type == "event_msg" && p.Type == "item_completed" {
		p.questionMessage = p.Item
		switch p.Type {
		case "AgentMessage":
			p.Type = "agent_message"
		case "UserMessage":
			p.Type = "user_message"
		default:
			return
		}
	} else if e.Type == "response_item" && p.Type == "message" && p.Role == "user" {
		e.Type, p.Type = "event_msg", "user_message"
	}
	if e.Type == "event_msg" && (p.Type == "agent_message" || p.Type == "user_message") && p.Message == "" {
		var content []struct{ Text string }
		if json.Unmarshal(p.Content, &content) == nil && len(content) > 0 {
			p.Message = content[0].Text
		}
	}
	switch {
	case e.Type == "event_msg" && p.Type == "task_started":
		*q = questionTurn{id: p.Turn, normal: p.Mode == "default"}
	case e.Type == "event_msg" && p.Type == "turn_aborted":
		*q = questionTurn{}
	case e.Type == "event_msg" && p.Type == "task_complete":
		q.completed = e.Timestamp
		if p.Turn != q.id {
			q.invalid = true
		}
	case e.Type == "event_msg" && p.Type == "agent_message":
		if len(p.Questions) > 0 {
			q.card = true
		} else if q.normal && p.Phase == "final_answer" && p.Delivery == "" && p.Message != "" {
			q.final = e.Timestamp
		}
	case e.Type == "response_item" && p.Type == "function_call" && p.Name == questionTool:
		var args struct{ Questions []json.RawMessage }
		if p.Call == "" || json.Unmarshal([]byte(p.Arguments), &args) != nil || len(args.Questions) == 0 {
			q.invalid = true
			return
		}
		q.asked, q.final = e.Timestamp, time.Time{}
		if len(q.pending) == 0 {
			q.card = false
			q.pending = map[string]bool{}
		}
		for i := range args.Questions {
			key, _ := json.Marshal([]any{questionTool, p.Call, i})
			q.pending[string(key)] = true
		}
	case e.Type == "event_msg" && p.Type == "user_message" && strings.HasPrefix(p.Message, replyStart):
		body, ok := strings.CutSuffix(strings.TrimSpace(p.Message), replyEnd)
		body = strings.TrimSpace(strings.TrimPrefix(body, replyStart))
		if strings.HasPrefix(body, "{") {
			body = "[" + body + "]"
		}
		var replies []struct {
			QuestionItemID string
			Answer         *string // an empty answer can mean Skip
		}
		if !ok || json.Unmarshal([]byte(body), &replies) != nil {
			q.invalid = true
			return
		}
		for _, reply := range replies {
			if reply.Answer != nil && q.pending[reply.QuestionItemID] {
				delete(q.pending, reply.QuestionItemID)
				q.answered = e.Timestamp
			}
		}
	}
}
