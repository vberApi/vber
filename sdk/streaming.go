package vber

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
)

// ServerSentEvent is one parsed SSE event.
type ServerSentEvent struct {
	Event string
	Data  string
	ID    string
}

// SSEReader parses an event stream (WHATWG rules: CRLF/LF/CR line ends, multi-line data, comments).
type SSEReader struct {
	r *bufio.Reader
}

// NewSSEReader reads events from r.
func NewSSEReader(r io.Reader) *SSEReader { return &SSEReader{r: bufio.NewReaderSize(r, 64*1024)} }

// readLine returns one line without its terminator (CR, LF or CRLF).
func (s *SSEReader) readLine() (string, error) {
	var b strings.Builder
	for {
		c, err := s.r.ReadByte()
		if err != nil {
			if b.Len() > 0 && errors.Is(err, io.EOF) {
				return b.String(), nil
			}
			return b.String(), err
		}
		switch c {
		case '\n':
			return b.String(), nil
		case '\r':
			if next, err := s.r.Peek(1); err == nil && next[0] == '\n' {
				_, _ = s.r.ReadByte()
			}
			return b.String(), nil
		default:
			b.WriteByte(c)
		}
	}
}

// Next returns the next event, or io.EOF at the end of the stream.
func (s *SSEReader) Next() (*ServerSentEvent, error) {
	ev := &ServerSentEvent{}
	var data []string
	seen := false
	for {
		line, err := s.readLine()
		if err != nil {
			if errors.Is(err, io.EOF) && seen {
				ev.Data = strings.Join(data, "\n")
				return ev, nil
			}
			return nil, err
		}
		if line == "" {
			if seen {
				ev.Data = strings.Join(data, "\n")
				return ev, nil
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "data":
			data = append(data, value)
			seen = true
		case "event":
			ev.Event = value
			seen = true
		case "id":
			ev.ID = value
		}
	}
}

// Stream is a streamed response. Use it like bufio.Scanner:
//
//	for stream.Next() { ev := stream.Current() }
//	if err := stream.Err(); err != nil { ... }
//
// An error event in the stream ends it with the matching *APIError. Always Close the stream; Close
// also ends it early, from any goroutine: Next then returns false and Err stays nil.
type Stream[T any] struct {
	resp      *http.Response
	sse       *SSEReader
	cancel    context.CancelFunc
	meta      ResponseMeta
	current   T
	err       error
	done      bool
	aborted   bool // ended by the caller's Close, before the end of the stream
	closed    atomic.Bool
	closeOnce sync.Once
	closeErr  error
	onItem    func(*T)
}

func newStream[T any](resp *http.Response, meta ResponseMeta, cancel context.CancelFunc) *Stream[T] {
	return &Stream[T]{resp: resp, sse: NewSSEReader(resp.Body), cancel: cancel, meta: meta}
}

// Next advances to the next event; false at the end of the stream, on an error, or once the stream
// is closed.
func (s *Stream[T]) Next() bool {
	if s.done {
		return false
	}
	for {
		if s.closed.Load() {
			// Closed by the caller: events still buffered are dropped and nothing is an error.
			s.done, s.aborted = true, true
			return false
		}
		ev, err := s.sse.Next()
		if err != nil {
			s.done = true
			if s.closed.Load() {
				s.aborted = true
				return false
			}
			if !errors.Is(err, io.EOF) {
				s.err = &ConnectionError{Err: err, IdempotencyKey: s.meta.IdempotencyKey}
			}
			_ = s.release()
			return false
		}
		if ev.Data == "[DONE]" {
			s.done = true
			_ = s.release()
			return false
		}
		if ev.Data == "" {
			continue
		}
		if isErrorEvent(ev) {
			s.done = true
			e := makeAPIError(0, []byte(ev.Data), s.meta.Header)
			e.IdempotencyKey = s.meta.IdempotencyKey
			s.err = e
			_ = s.release()
			return false
		}
		var v T
		if err := json.Unmarshal([]byte(ev.Data), &v); err != nil {
			s.done = true
			s.err = &APIError{Message: "malformed stream event: " + err.Error(), Body: []byte(ev.Data), IdempotencyKey: s.meta.IdempotencyKey, unreadable: true}
			_ = s.release()
			return false
		}
		s.current = v
		if s.onItem != nil {
			s.onItem(&s.current)
		}
		return true
	}
}

func isErrorEvent(ev *ServerSentEvent) bool {
	if ev.Event == "error" {
		return true
	}
	if !strings.Contains(ev.Data, `"error"`) {
		return false
	}
	var head struct {
		Error  json.RawMessage `json:"error"`
		Type   *string         `json:"type"`
		Object *string         `json:"object"`
	}
	if json.Unmarshal([]byte(ev.Data), &head) != nil {
		return false
	}
	return len(head.Error) > 0 && !bytes.Equal(head.Error, []byte("null")) && head.Object == nil && (head.Type == nil || *head.Type == "error")
}

// Current returns the event read by the last successful Next.
func (s *Stream[T]) Current() T { return s.current }

// Err returns the error that ended the stream, if any.
func (s *Stream[T]) Err() error { return s.err }

// Meta returns the transport facts of the streamed response.
func (s *Stream[T]) Meta() ResponseMeta { return s.meta }

// Close ends the stream and releases the connection (the request is canceled server-side if still
// running). It is safe to call more than once and from another goroutine; after it, Next returns
// false and Err reports nothing for the close itself.
func (s *Stream[T]) Close() error {
	s.closed.Store(true)
	return s.release()
}

// release cancels the request and closes the body, once.
func (s *Stream[T]) release() error {
	s.closeOnce.Do(func() {
		if s.cancel != nil {
			s.cancel()
		}
		if s.resp != nil {
			s.closeErr = s.resp.Body.Close()
		}
	})
	return s.closeErr
}

// ChatCompletionStream is a chat completion stream with an accumulator.
type ChatCompletionStream struct {
	*Stream[ChatCompletionChunk]
	// Usage holds the final usage (tokens and Cost) once the stream has ended.
	Usage *ChatUsage
	acc   chatAccumulator
}

func newChatStream(resp *http.Response, meta ResponseMeta, cancel context.CancelFunc) *ChatCompletionStream {
	cs := &ChatCompletionStream{Stream: newStream[ChatCompletionChunk](resp, meta, cancel)}
	cs.onItem = func(ch *ChatCompletionChunk) {
		if ch.Usage != nil {
			cs.Usage = ch.Usage
		}
		cs.acc.add(ch)
	}
	return cs
}

// FinalCompletion reads the rest of the stream and joins everything read into one ChatCompletion.
// After Close nothing more is read: it returns the completion when the final usage chunk had already
// arrived, and otherwise an error saying the stream was closed before it.
func (s *ChatCompletionStream) FinalCompletion() (*ChatCompletion, error) {
	for s.Next() {
	}
	if err := s.Err(); err != nil {
		return nil, err
	}
	if s.aborted && s.Usage == nil {
		return nil, errors.New("vber: the stream was closed before its final usage chunk")
	}
	return s.acc.result(s.Usage, s.meta)
}

type chatChoiceAcc struct {
	content, reasoning, refusal strings.Builder
	finish                      string
	tools                       map[int]*ChatToolCall
}

type chatAccumulator struct {
	head    *ChatCompletionChunk
	choices map[int]*chatChoiceAcc
}

func (a *chatAccumulator) add(ch *ChatCompletionChunk) {
	if a.head == nil {
		h := *ch
		a.head = &h
		a.choices = map[int]*chatChoiceAcc{}
	}
	for _, c := range ch.Choices {
		acc := a.choices[c.Index]
		if acc == nil {
			acc = &chatChoiceAcc{tools: map[int]*ChatToolCall{}}
			a.choices[c.Index] = acc
		}
		if c.Delta.Content != nil {
			acc.content.WriteString(*c.Delta.Content)
		}
		if c.Delta.ReasoningContent != nil {
			acc.reasoning.WriteString(*c.Delta.ReasoningContent)
		}
		if c.Delta.Refusal != nil {
			acc.refusal.WriteString(*c.Delta.Refusal)
		}
		if c.FinishReason != nil && *c.FinishReason != "" {
			acc.finish = *c.FinishReason
		}
		for _, t := range c.Delta.ToolCalls {
			tc := acc.tools[t.Index]
			if tc == nil {
				tc = &ChatToolCall{Type: "function"}
				acc.tools[t.Index] = tc
			}
			if t.ID != "" {
				tc.ID = t.ID
			}
			if t.Function != nil {
				tc.Function.Name += t.Function.Name
				tc.Function.Arguments += t.Function.Arguments
			}
		}
	}
}

func (a *chatAccumulator) result(usage *ChatUsage, meta ResponseMeta) (*ChatCompletion, error) {
	if a.head == nil || usage == nil {
		return nil, &APIError{Message: "the stream ended before its final usage chunk", IdempotencyKey: meta.IdempotencyKey, unreadable: true}
	}
	out := &ChatCompletion{ID: a.head.ID, Object: "chat.completion", Created: a.head.Created, Model: a.head.Model, Usage: *usage}
	idx := make([]int, 0, len(a.choices))
	for i := range a.choices {
		idx = append(idx, i)
	}
	sort.Ints(idx)
	for _, i := range idx {
		acc := a.choices[i]
		msg := ChatCompletionMessage{Role: "assistant"}
		if s := acc.content.String(); s != "" || len(acc.tools) == 0 {
			msg.Content = &s
		}
		if s := acc.reasoning.String(); s != "" {
			msg.ReasoningContent = &s
		}
		if s := acc.refusal.String(); s != "" {
			msg.Refusal = &s
		}
		ti := make([]int, 0, len(acc.tools))
		for k := range acc.tools {
			ti = append(ti, k)
		}
		sort.Ints(ti)
		for _, k := range ti {
			msg.ToolCalls = append(msg.ToolCalls, *acc.tools[k])
		}
		finish := acc.finish
		if finish == "" {
			finish = "stop"
		}
		out.Choices = append(out.Choices, ChatCompletionChoice{Index: i, Message: msg, FinishReason: finish})
	}
	out.setResponse(meta, nil)
	return out, nil
}
