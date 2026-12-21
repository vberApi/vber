package vber_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	vber "go.vber.ai/sdk"
)

var ctx = context.Background()

func TestChatSyncAndStream(t *testing.T) {
	needFixtures(t)
	s := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
		if r.Header.Get("Accept") == "text/event-stream" {
			write(w, fixture(t, "chat_stream"))
			return
		}
		write(w, fixture(t, "chat_completion"))
	})
	c := newClient(t, s)
	out, err := c.Chat.Completions.New(ctx, vber.ChatCompletionParams{Model: "dev-chat", Messages: msgs})
	if err != nil || out.Usage.Cost != out.Meta().Cost || out.Choices[0].FinishReason != "stop" {
		t.Fatalf("%+v %v", out, err)
	}
	stream, err := c.Chat.Completions.NewStreaming(ctx, vber.ChatCompletionParams{Model: "dev-chat", Messages: msgs})
	if err != nil {
		t.Fatal(err)
	}
	if s.json(t, 1)["stream"] != true {
		t.Fatal("stream flag")
	}
	var text strings.Builder
	for stream.Next() {
		ch := stream.Current()
		if len(ch.Choices) > 0 && ch.Choices[0].Delta.Content != nil {
			text.WriteString(*ch.Choices[0].Delta.Content)
		}
	}
	if stream.Err() != nil || text.Len() == 0 || stream.Usage == nil || stream.Usage.Cost != "0.0001" {
		t.Fatalf("stream %v %q", stream.Err(), text.String())
	}
	again, _ := c.Chat.Completions.NewStreaming(ctx, vber.ChatCompletionParams{Model: "dev-chat", Messages: msgs})
	final, err := again.FinalCompletion()
	if err != nil || final.Choices[0].Message.Text() != text.String() || final.Usage.TotalTokens != stream.Usage.TotalTokens {
		t.Fatalf("final %+v %v", final, err)
	}
}

func TestStreamErrorEvent(t *testing.T) {
	sse := "data: {\"id\":\"req_1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Hi\"},\"finish_reason\":null}]}\n\n" +
		"data: {\"error\":{\"type\":\"api_error\",\"code\":\"generation_failed\",\"message\":\"Generation failed.\",\"request_id\":\"req_1\"}}\n\ndata: [DONE]\n\n"
	s := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, sse)
	})
	stream, err := newClient(t, s).Chat.Completions.NewStreaming(ctx, vber.ChatCompletionParams{Model: "m", Messages: msgs})
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for stream.Next() {
		n++
	}
	var apiErr *vber.APIError
	if n != 1 || !errors.As(stream.Err(), &apiErr) || !errors.Is(stream.Err(), vber.ErrGenerationFailed) || apiErr.Status != 0 {
		t.Fatalf("n=%d err=%v", n, stream.Err())
	}
}

func chunkSSE(n int, usage bool) string {
	var b strings.Builder
	for i := range n {
		b.WriteString(`data: {"id":"req_1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"w` + strconv.Itoa(i) + ` "},"finish_reason":null}]}` + "\n\n")
	}
	if usage {
		b.WriteString(`data: {"id":"req_1","object":"chat.completion.chunk","created":1,"model":"m","choices":[],"usage":{"prompt_tokens":1,"completion_tokens":2,"total_tokens":3,"cost":"0.0001"}}` + "\n\n")
	}
	b.WriteString("data: [DONE]\n\n")
	return b.String()
}

func TestStreamCloseMidLoop(t *testing.T) {
	s := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, chunkSSE(15, true)) // one write: the client has it all buffered
	})
	c := newClient(t, s)
	stream, err := c.Chat.Completions.NewStreaming(ctx, vber.ChatCompletionParams{Model: "m", Messages: msgs})
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for stream.Next() {
		n++
		if n == 2 {
			if err := stream.Close(); err != nil {
				t.Fatal(err)
			}
		}
	}
	if n != 2 || stream.Err() != nil || stream.Usage != nil {
		t.Fatalf("read %d after Close, Err %v, Usage %v", n, stream.Err(), stream.Usage)
	}
	if stream.Next() || stream.Close() != nil {
		t.Fatal("closed stream advanced or failed to close twice")
	}
	if out, err := stream.FinalCompletion(); out != nil || err == nil || errors.Is(err, vber.ErrConnection) || !strings.Contains(err.Error(), "closed before") {
		t.Fatalf("FinalCompletion after Close: %v %v", out, err)
	}

	// Closing after the end (the defer pattern) keeps the result.
	done, err := c.Chat.Completions.NewStreaming(ctx, vber.ChatCompletionParams{Model: "m", Messages: msgs})
	if err != nil {
		t.Fatal(err)
	}
	for done.Next() {
	}
	_ = done.Close()
	if out, err := done.FinalCompletion(); err != nil || *out.Choices[0].Message.Content != wordsUpTo(15) || out.Usage.Cost != "0.0001" {
		t.Fatalf("%+v %v", out, err)
	}
}

func wordsUpTo(n int) string {
	var b strings.Builder
	for i := range n {
		b.WriteString("w" + strconv.Itoa(i) + " ")
	}
	return b.String()
}

// streamThenHold sends one chunk and holds the response open until the client goes away.
func streamThenHold(w http.ResponseWriter, r *http.Request, _ int) {
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = io.WriteString(w, strings.TrimSuffix(chunkSSE(1, false), "data: [DONE]\n\n"))
	w.(http.Flusher).Flush()
	<-r.Context().Done()
}

func TestStreamCloseFromAnotherGoroutine(t *testing.T) {
	s := newServer(t, streamThenHold)
	stream, err := newClient(t, s).Chat.Completions.NewStreaming(ctx, vber.ChatCompletionParams{Model: "m", Messages: msgs})
	if err != nil {
		t.Fatal(err)
	}
	if !stream.Next() {
		t.Fatal(stream.Err())
	}
	go func() { time.Sleep(50 * time.Millisecond); _ = stream.Close() }()
	if stream.Next() || stream.Err() != nil {
		t.Fatalf("Err after Close: %v", stream.Err())
	}
}

func TestCanceledContextErrors(t *testing.T) {
	s := newServer(t, streamThenHold)
	c := newClient(t, s)
	sctx, cancel := context.WithCancel(ctx)
	stream, err := c.Chat.Completions.NewStreaming(sctx, vber.ChatCompletionParams{Model: "m", Messages: msgs})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Close() }()
	if !stream.Next() {
		t.Fatal(stream.Err())
	}
	cancel()
	var cerr *vber.ConnectionError
	if stream.Next() || !errors.As(stream.Err(), &cerr) || !errors.Is(stream.Err(), context.Canceled) {
		t.Fatalf("stream after cancel: %v", stream.Err())
	}
	expired, stop := context.WithTimeout(ctx, time.Nanosecond)
	defer stop()
	<-expired.Done()
	if _, err := c.Account.Get(expired); err != context.DeadlineExceeded {
		t.Fatalf("expired ctx: %v", err)
	}
}

func TestMessagesResponses(t *testing.T) {
	needFixtures(t)
	s := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
		switch {
		case r.URL.Path == "/v1/messages" && r.Header.Get("Accept") == "text/event-stream":
			write(w, fixture(t, "messages_stream"))
		case r.URL.Path == "/v1/messages":
			write(w, fixture(t, "messages_create"))
		default:
			write(w, fixture(t, "responses_create"))
		}
	})
	c := newClient(t, s)
	m, err := c.Messages.New(ctx, vber.MessageParams{Model: "dev-chat", MaxTokens: 64, Messages: []map[string]any{{"role": "user", "content": "hi"}}})
	if err != nil || m.Type != "message" || m.Text() == "" || m.Usage.Cost != m.Meta().Cost {
		t.Fatalf("%+v %v", m, err)
	}
	st, err := c.Messages.NewStreaming(ctx, vber.MessageParams{Model: "dev-chat", MaxTokens: 64, Messages: []map[string]any{{"role": "user", "content": "hi"}}})
	if err != nil {
		t.Fatal(err)
	}
	var types []string
	for st.Next() {
		types = append(types, st.Current().Type)
	}
	if st.Err() != nil || types[0] != "message_start" || types[len(types)-1] != "message_stop" {
		t.Fatalf("%v %v", types, st.Err())
	}
	r, err := c.Responses.New(ctx, vber.ResponseParams{Model: "dev-chat", Input: "hi"})
	if err != nil || r.Status != "completed" || r.OutputText() == "" {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestQuotesSendDryRun(t *testing.T) {
	needFixtures(t)
	s := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) { write(w, fixture(t, "chat_quote")) })
	c := newClient(t, s)
	q, err := c.Chat.Completions.Quote(ctx, vber.ChatCompletionParams{Model: "dev-chat", Messages: msgs})
	if err != nil || q.Object != "quote" || len(q.CostEstimate) == 0 {
		t.Fatalf("%+v %v", q, err)
	}
	_, _ = c.Tasks.Quote(ctx, vber.TaskCreateParams{Model: "v", Input: map[string]any{"prompt": "x"}})
	_, _ = c.Images.Quote(ctx, vber.ImageGenerateParams{Model: "i", Prompt: "x"})
	_, _ = c.Embeddings.Quote(ctx, vber.EmbeddingParams{Model: "e", Input: "x"})
	_, _ = c.Audio.Speech.Quote(ctx, vber.SpeechParams{Model: "s", Input: "x", Voice: "v"})
	_, _ = c.Videos.Quote(ctx, vber.VideoCreateParams{Model: "v", Prompt: "x"})
	_, _ = c.Messages.Quote(ctx, vber.MessageParams{Model: "m", MaxTokens: 8})
	_, _ = c.Responses.Quote(ctx, vber.ResponseParams{Model: "m", Input: "x"})
	want := []string{"/v1/chat/completions", "/v1/tasks", "/v1/images/generations", "/v1/embeddings", "/v1/audio/speech", "/v1/videos", "/v1/messages", "/v1/responses"}
	for i, p := range want {
		if s.call(i).Path != p || s.json(t, i)["dry_run"] != true {
			t.Fatalf("call %d: %s %s", i, s.call(i).Path, s.call(i).Body)
		}
	}
}

func TestQuoteChargeBasisAndMaxCost(t *testing.T) {
	needFixtures(t)
	s := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
		if r.URL.Path == "/v1/tasks" {
			write(w, fixture(t, "task_quote"))
			return
		}
		write(w, fixture(t, "chat_quote"))
	})
	c := newClient(t, s)
	q, err := c.Tasks.Quote(ctx, vber.TaskCreateParams{Model: "v", Input: map[string]any{"prompt": "x"}, MaxCost: "5.0000"})
	if err != nil || q.ChargeBasis != "actual_usage" || q.MaxCost == nil || *q.MaxCost != "5.0000" {
		t.Fatalf("%+v %v", q, err)
	}
	if got := s.json(t, 0); got["max_cost"] != "5.0000" || got["dry_run"] != true {
		t.Fatalf("%v", got)
	}
	q, err = c.Chat.Completions.Quote(ctx, vber.ChatCompletionParams{Model: "dev-chat", Messages: msgs})
	if err != nil || q.MaxCost != nil {
		t.Fatalf("%+v %v", q, err)
	}
	if _, set := s.json(t, 1)["max_cost"]; set {
		t.Fatal("an empty MaxCost is not sent")
	}
}

func TestMaxCostReachesEveryBillableCall(t *testing.T) {
	needFixtures(t)
	s := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
		stream := r.Header.Get("Accept") == "text/event-stream"
		names := map[string]string{"/v1/audio/speech": "speech", "/v1/audio/transcriptions": "transcription", "/v1/embeddings": "embeddings",
			"/v1/tasks": "task_create", "/v1/videos": "video_create", "/v1/responses": "responses_create",
			"/v1/chat/completions": "chat_completion", "/v1/messages": "messages_create", "/v1/images/generations": "image_generation", "/v1/images/edits": "image_generation"}
		name := names[r.URL.Path]
		if stream && r.URL.Path == "/v1/chat/completions" {
			name = "chat_stream"
		}
		write(w, fixture(t, name))
	})
	c := newClient(t, s)
	const capUSD = "0.5000"
	file := func() vber.FileData { return vber.FileData{Filename: "a.png", Reader: strings.NewReader("x")} }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := c.Chat.Completions.New(ctx, vber.ChatCompletionParams{Model: "m", Messages: msgs, MaxCost: capUSD})
	must(err)
	st, err := c.Chat.Completions.NewStreaming(ctx, vber.ChatCompletionParams{Model: "m", Messages: msgs, MaxCost: capUSD})
	must(err)
	_, err = st.FinalCompletion()
	must(err)
	_, err = c.Embeddings.New(ctx, vber.EmbeddingParams{Model: "e", Input: "x", MaxCost: capUSD})
	must(err)
	_, err = c.Images.Generate(ctx, vber.ImageGenerateParams{Model: "i", Prompt: "x", MaxCost: capUSD})
	must(err)
	_, err = c.Images.Edit(ctx, vber.ImageEditParams{Model: "i", Prompt: "x", Image: []string{"https://example.com/a.png"}, MaxCost: capUSD})
	must(err)
	_, err = c.Images.Edit(ctx, vber.ImageEditParams{Model: "i", Prompt: "x", ImageFiles: []vber.FileData{file()}, MaxCost: capUSD})
	must(err)
	audio, err := c.Audio.Speech.New(ctx, vber.SpeechParams{Model: "s", Input: "x", Voice: "v", MaxCost: capUSD})
	must(err)
	_, _ = audio.Bytes()
	_, err = c.Audio.Transcriptions.New(ctx, vber.TranscriptionParams{Model: "t", File: file(), MaxCost: capUSD})
	must(err)
	_, err = c.Tasks.New(ctx, vber.TaskCreateParams{Model: "v", Input: map[string]any{"prompt": "x"}, MaxCost: capUSD})
	must(err)
	_, err = c.Videos.New(ctx, vber.VideoCreateParams{Model: "v", Prompt: "x", MaxCost: capUSD})
	must(err)
	_, err = c.Videos.New(ctx, vber.VideoCreateParams{Model: "v", Prompt: "x", InputReferenceFile: vber.Ptr(file()), MaxCost: capUSD})
	must(err)
	_, err = c.Messages.New(ctx, vber.MessageParams{Model: "m", MaxTokens: 8, Messages: []map[string]any{{"role": "user", "content": "x"}}, MaxCost: capUSD})
	must(err)
	_, err = c.Responses.New(ctx, vber.ResponseParams{Model: "m", Input: "x", MaxCost: capUSD})
	must(err)
	if s.count() != 13 {
		t.Fatalf("%d calls", s.count())
	}
	for i := 0; i < s.count(); i++ {
		call := s.call(i)
		if strings.HasPrefix(call.Header.Get("Content-Type"), "multipart/form-data") {
			if !bytes.Contains(call.Body, []byte("name=\"max_cost\"\r\n\r\n"+capUSD+"\r\n")) {
				t.Errorf("%s multipart lacks max_cost", call.Path)
			}
		} else if s.json(t, i)["max_cost"] != capUSD {
			t.Errorf("%s JSON lacks max_cost: %s", call.Path, call.Body)
		}
	}
}

func TestMaxCostExceededIsTypedAndNotRetried(t *testing.T) {
	needFixtures(t)
	s := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) { write(w, fixture(t, "error_402_max_cost")) })
	c := newClient(t, s, vber.WithMaxRetries(2))
	_, err := c.Images.Generate(ctx, vber.ImageGenerateParams{Model: "i", Prompt: "x", MaxCost: "0.0001"})
	var apiErr *vber.APIError
	if !errors.As(err, &apiErr) || !errors.Is(err, vber.ErrMaxCostExceeded) || !errors.Is(err, vber.ErrBilling) {
		t.Fatalf("%T %v", err, err)
	}
	if apiErr.Status != 402 || apiErr.Code != "max_cost_exceeded" || apiErr.Param != "max_cost" || s.count() != 1 {
		t.Fatalf("%+v after %d calls", apiErr, s.count())
	}
}

func TestEmbeddingsImagesEdit(t *testing.T) {
	needFixtures(t)
	s := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
		if r.URL.Path == "/v1/embeddings" {
			write(w, fixture(t, "embeddings"))
			return
		}
		write(w, fixture(t, "image_generation"))
	})
	c := newClient(t, s)
	e, err := c.Embeddings.New(ctx, vber.EmbeddingParams{Model: "dev-embedding", Input: "fox"})
	if err != nil {
		t.Fatal(err)
	}
	if v, err := e.Vector(0); err != nil || len(v) == 0 || e.Usage.Cost != e.Meta().Cost {
		t.Fatalf("vector %v %v", v, err)
	}
	img, err := c.Images.Generate(ctx, vber.ImageGenerateParams{Model: "seedream-4-0", Prompt: "fox", Size: "1024x1024"})
	if err != nil || img.Data[0].URL == "" || img.Cost != img.Meta().Cost {
		t.Fatalf("%+v %v", img, err)
	}
	_, _ = c.Images.Edit(ctx, vber.ImageEditParams{Model: "m", Prompt: "p", Image: []string{"https://example.com/a.png"}})
	if s.json(t, 2)["image"] != "https://example.com/a.png" {
		t.Fatal("json edit")
	}
	_, err = c.Images.Edit(ctx, vber.ImageEditParams{Model: "m", Prompt: "p", N: vber.Ptr(2),
		ImageFiles: []vber.FileData{{Filename: "a.png", ContentType: "image/png", Reader: bytes.NewReader([]byte{1})}, {Reader: bytes.NewReader([]byte{2})}},
		MaskFile:   &vber.FileData{Filename: "m.png", Reader: bytes.NewReader([]byte{3})}})
	if err != nil {
		t.Fatal(err)
	}
	call := s.call(3)
	if !strings.HasPrefix(call.Header.Get("Content-Type"), "multipart/form-data") || bytes.Count(call.Body, []byte(`name="image"`)) != 2 || !bytes.Contains(call.Body, []byte(`name="mask"`)) || !bytes.Contains(call.Body, []byte("name=\"n\"\r\n\r\n2")) {
		t.Fatalf("multipart %s", call.Body)
	}
}

func TestSpeechAndTranscription(t *testing.T) {
	needFixtures(t)
	s := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
		if r.URL.Path == "/v1/audio/speech" {
			write(w, fixture(t, "speech"))
			return
		}
		write(w, fixture(t, "transcription"))
	})
	c := newClient(t, s)
	audio, err := c.Audio.Speech.New(ctx, vber.SpeechParams{Model: "s", Input: "Hello", Voice: "v"})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := audio.Bytes()
	if audio.ContentType != "audio/mpeg" || audio.Meta().Cost != "0.0012" || string(b[:3]) != "ID3" {
		t.Fatalf("%v %v", audio.ContentType, audio.Meta())
	}
	tr, err := c.Audio.Transcriptions.New(ctx, vber.TranscriptionParams{Model: "t", Language: "en", File: vber.FileData{Filename: "a.wav", Reader: strings.NewReader("RIFF")}})
	if err != nil || tr.Text != "Red foxes hunt by sound." {
		t.Fatalf("%+v %v", tr, err)
	}
	if !bytes.Contains(s.call(1).Body, []byte(`filename="a.wav"`)) || !bytes.Contains(s.call(1).Body, []byte(`name="language"`)) {
		t.Fatal("multipart transcription")
	}
}

func TestTasksCreateWaitListCancel(t *testing.T) {
	needFixtures(t)
	list := fixtureBody(t, "task_list")
	s := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/tasks":
			write(w, fixture(t, "task_create_wait"))
		case strings.HasSuffix(r.URL.Path, "/cancel"):
			write(w, fixture(t, "task_cancel"))
		case r.URL.Query().Get("cursor") != "":
			page := map[string]any{"object": "list", "data": list["data"].([]any)[:1], "next_cursor": nil}
			writeJSON(w, 200, page)
		default:
			write(w, fixture(t, "task_list"))
		}
	})
	c := newClient(t, s)
	task, err := c.Tasks.New(ctx, vber.TaskCreateParams{Model: "seedance-1-0-pro-fast", Input: map[string]any{"prompt": "x"}}, vber.WithWait(90e9))
	if err != nil || s.call(0).Header.Get("Prefer") != "wait=60" || task.Status != vber.TaskSucceeded || *task.Cost != task.Meta().Cost {
		t.Fatalf("%+v %v %v", task, err, s.call(0).Header)
	}
	var ids []string
	for task, err := range c.Tasks.ListAll(ctx, vber.TaskListParams{Limit: 2, Status: vber.TaskSucceeded}) {
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, task.ID)
	}
	if len(ids) != 3 || s.call(2).Query["cursor"][0] != list["next_cursor"] || s.call(2).Query["status"][0] != "succeeded" {
		t.Fatalf("ids %v", ids)
	}
	ct, err := c.Tasks.Cancel(ctx, "task_1")
	if err != nil || ct.Object != "task" || s.call(3).Path != "/v1/tasks/task_1/cancel" || s.call(3).Method != http.MethodPost {
		t.Fatalf("cancel %v", err)
	}
	if ct.Status != vber.TaskCanceled || *ct.Cost != "0.0000" || ct.StartedAt != nil || ct.QueuePosition != nil || ct.QueuedAt == nil {
		t.Fatalf("a canceled queued task is free and never started: %+v", ct)
	}
	nc := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) { write(w, fixture(t, "error_409_not_cancellable")) })
	_, err = newClient(t, nc).Tasks.Cancel(ctx, "task_1")
	var apiErr *vber.APIError
	if !errors.As(err, &apiErr) || !errors.Is(err, vber.ErrTaskNotCancellable) || apiErr.Message != "This task has already started or finished and can no longer be canceled." {
		t.Fatalf("not cancellable %v", err)
	}
	if _, err := newClient(t, nc).Videos.Delete(ctx, "task_1"); !errors.Is(err, vber.ErrTaskNotCancellable) {
		t.Fatalf("video delete %v", err)
	}
}

func TestQueuedTaskAndOnUpdate(t *testing.T) {
	needFixtures(t)
	queued, done := fixtureBody(t, "task_queued"), fixtureBody(t, "task_succeeded")
	with := func(m map[string]any, kv ...any) map[string]any {
		out := map[string]any{}
		for k, v := range m {
			out[k] = v
		}
		for i := 0; i < len(kv); i += 2 {
			out[kv[i].(string)] = kv[i+1]
		}
		return out
	}
	states := []map[string]any{with(queued, "queue_position", 3), with(queued, "queue_position", 2), queued,
		with(queued, "status", "processing", "queue_position", nil, "started_at", queued["created_at"]), done}
	s := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) { writeJSON(w, 200, states[min(i, len(states)-1)]) })
	var seen []string
	task, err := newClient(t, s).Tasks.Wait(ctx, "task_x", vber.WaitOptions{PollInterval: 5e6, MaxPollInterval: 5e6, OnUpdate: func(t *vber.Task) {
		pos := "-"
		if t.QueuePosition != nil {
			pos = strconv.Itoa(*t.QueuePosition)
		}
		seen = append(seen, string(t.Status)+":"+pos)
	}})
	if err != nil || task.Status != vber.TaskSucceeded {
		t.Fatalf("%v %v", task, err)
	}
	if got := strings.Join(seen, " "); got != "queued:3 queued:2 queued:1 processing:- succeeded:-" {
		t.Fatalf("OnUpdate saw %s", got)
	}
	first := states[2]
	q := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) { writeJSON(w, 200, first) })
	got, err := newClient(t, q).Tasks.Get(ctx, "task_x")
	if err != nil || got.Status != vber.TaskQueued || got.QueuePosition == nil || *got.QueuePosition != 1 || got.QueuedAt == nil || got.StartedAt != nil ||
		!got.Status.Cancellable() || vber.TaskSucceeded.Cancellable() {
		t.Fatalf("queued task %+v %v", got, err)
	}

	// Run: a task that never left the queue fails with queue_timeout and is not charged.
	timedOut := with(queued, "status", "failed", "queue_position", nil, "cost", "0.0000", "error", map[string]any{"type": "rate_limit_error",
		"code": "queue_timeout", "message": "The task waited in the queue longer than the maximum queue time and was not started. Nothing was charged."})
	r := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
		if i == 0 {
			writeJSON(w, 200, queued)
			return
		}
		writeJSON(w, 200, timedOut)
	})
	var runSeen []string
	_, err = newClient(t, r).Tasks.Run(ctx, vber.TaskCreateParams{Model: "v"}, vber.WaitOptions{PollInterval: 5e6, OnUpdate: func(t *vber.Task) { runSeen = append(runSeen, string(t.Status)) }})
	var tf *vber.TaskFailedError
	if !errors.As(err, &tf) || tf.Code() != "queue_timeout" || *tf.Task.Cost != "0.0000" || strings.Join(runSeen, " ") != "queued failed" {
		t.Fatalf("run %v %v", err, runSeen)
	}
}

func TestWaitPollsAndRunFails(t *testing.T) {
	needFixtures(t)
	queued, done := fixtureBody(t, "task_create"), fixtureBody(t, "task_succeeded")
	s := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
		if i < 2 {
			writeJSON(w, 200, queued)
			return
		}
		writeJSON(w, 200, done)
	})
	c := newClient(t, s)
	task, err := c.Tasks.Wait(ctx, queued["id"].(string), vber.WaitOptions{PollInterval: 10e6})
	if err != nil || task.Status != vber.TaskSucceeded || s.count() != 3 {
		t.Fatalf("%v %v calls %d", task, err, s.count())
	}
	// The quote stays beside the charge once the task is terminal; no max_cost was set.
	// It is an estimate, not a cap, so the charge may differ from it.
	if task.Cost == nil || task.CostEstimate == nil || task.MaxCost != nil {
		t.Fatalf("finished task cost %v estimate %v max_cost %v", task.Cost, task.CostEstimate, task.MaxCost)
	}
	capped := map[string]any{}
	for k, v := range done {
		capped[k] = v
	}
	capped["max_cost"] = "0.5000"
	m := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) { writeJSON(w, 200, capped) })
	if got, err := newClient(t, m).Tasks.Get(ctx, "task_1"); err != nil || got.MaxCost == nil || *got.MaxCost != "0.5000" {
		t.Fatalf("max_cost %v %v", got, err)
	}
	failed := map[string]any{}
	for k, v := range done {
		failed[k] = v
	}
	failed["status"], failed["output"], failed["cost"] = "failed", nil, "0.0000"
	failed["error"] = map[string]any{"type": "api_error", "code": "generation_failed", "message": "Generation failed."}
	f := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) { writeJSON(w, 200, failed) })
	_, err = newClient(t, f).Tasks.Run(ctx, vber.TaskCreateParams{Model: "v", Input: map[string]any{}}, vber.WaitOptions{})
	var tf *vber.TaskFailedError
	if !errors.As(err, &tf) || tf.Code() != "generation_failed" || *tf.Task.Cost != "0.0000" || !strings.HasPrefix(f.call(0).Header.Get("Prefer"), "wait=") {
		t.Fatalf("err %v", err)
	}
	waiting := fixtureBody(t, "task_queued")
	q := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) { writeJSON(w, 200, waiting) })
	_, err = newClient(t, q).Tasks.Wait(ctx, "task_x", vber.WaitOptions{MaxWait: 60e6, PollInterval: 20e6})
	var wt *vber.WaitTimeoutError
	if !errors.As(err, &wt) || wt.Task.ID != waiting["id"] || !strings.Contains(err.Error(), "still queued (position 1)") {
		t.Fatalf("err %v", err)
	}
}

func TestDownloadsNeverSendTheKey(t *testing.T) {
	cdn := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write([]byte("\x00\x00\x00\x18ftypmp42"))
	})
	api := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
		w.Header().Set("Location", cdn.URL+"/r/out.mp4")
		w.WriteHeader(http.StatusFound)
	})
	c := newClient(t, api, vber.WithHeader("X-Secret", "s"))
	task := &vber.Task{ID: "task_1", Status: vber.TaskSucceeded, Output: map[string]any{"thumbnail_url": cdn.URL + "/t.jpg", "video_url": cdn.URL + "/v.mp4"}}
	if urls := task.OutputURLs(); len(urls) != 2 || !strings.HasSuffix(urls[0], "/v.mp4") {
		t.Fatalf("urls %v", urls)
	}
	path := filepath.Join(t.TempDir(), "o.mp4")
	n, err := c.Tasks.DownloadTo(ctx, task, path)
	if err != nil || n != 12 {
		t.Fatalf("%d %v", n, err)
	}
	if b, _ := os.ReadFile(path); string(b[4:8]) != "ftyp" {
		t.Fatal("file content")
	}
	if h := cdn.call(0).Header; h.Get("Authorization") != "" || h.Get("X-Secret") != "" {
		t.Fatalf("CDN got %v", h)
	}
	v, err := c.Videos.DownloadContent(ctx, "task_1", "thumbnail")
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := v.Bytes(); len(b) != 12 {
		t.Fatal("video bytes")
	}
	if api.call(0).Query["variant"][0] != "thumbnail" || api.call(0).Header.Get("Authorization") == "" || cdn.call(1).Header.Get("Authorization") != "" {
		t.Fatal("redirect handling")
	}
	if _, err := c.Tasks.Download(ctx, &vber.Task{ID: "t", Status: vber.TaskFailed}, 0); err == nil {
		t.Fatal("failed task downloaded")
	}
}

func TestDownloadErrorHidesStorageBody(t *testing.T) {
	const xml = `<?xml version="1.0"?><Error><Code>AccessDenied</Code><BucketName>results-bucket</BucketName><Key>tasks/task_1/out.mp4</Key></Error>`
	cdn := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, xml)
	})
	api := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
		w.Header().Set("Location", cdn.URL+"/tasks/task_1/out.mp4?X-Amz-Signature=abc")
		w.WriteHeader(http.StatusFound)
	})
	c := newClient(t, api)
	host := strings.TrimPrefix(cdn.URL, "http://")
	task := &vber.Task{ID: "task_1", Status: vber.TaskSucceeded, Output: map[string]any{"video_url": cdn.URL + "/tasks/task_1/out.mp4?X-Amz-Signature=abc"}}
	_, err1 := c.Tasks.Download(ctx, task, 0)
	_, err2 := c.Videos.DownloadContent(ctx, "task_1", "")
	for _, err := range []error{err1, err2} {
		var apiErr *vber.APIError
		if !errors.As(err, &apiErr) || !errors.Is(err, vber.ErrPermissionDenied) || apiErr.Status != 403 {
			t.Fatalf("class: %v", err)
		}
		if apiErr.Message != "could not download the file: HTTP 403 from "+host || len(apiErr.Body) != 0 {
			t.Fatalf("message %q body %q", apiErr.Message, apiErr.Body)
		}
		for _, leak := range []string{"results-bucket", "tasks/", "Signature", "AccessDenied"} {
			if strings.Contains(err.Error(), leak) {
				t.Fatalf("%q leaks %q", err.Error(), leak)
			}
		}
	}
	// A download from the API's own host keeps the API error.
	own := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
		writeJSON(w, 404, map[string]any{"error": map[string]any{"type": "not_found_error", "code": "resource_not_found", "message": "No such file."}})
	})
	_, err := newClient(t, own).Tasks.Download(ctx, &vber.Task{ID: "t", Status: vber.TaskSucceeded, Output: map[string]any{"video_url": own.URL + "/v1/files/f/content"}}, 0)
	var apiErr *vber.APIError
	if !errors.As(err, &apiErr) || apiErr.Code != "resource_not_found" || apiErr.Message != "No such file." {
		t.Fatalf("API host download: %v", err)
	}
}

func TestVideosCreateListDelete(t *testing.T) {
	needFixtures(t)
	s := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
		switch r.Method {
		case http.MethodDelete:
			writeJSON(w, 200, map[string]any{"id": "task_1", "object": "video.deleted", "deleted": true})
		case http.MethodGet:
			write(w, fixture(t, "video_list"))
		default:
			write(w, fixture(t, "video_create"))
		}
	})
	c := newClient(t, s)
	v, err := c.Videos.New(ctx, vber.VideoCreateParams{Model: "m", Prompt: "fox", Seconds: "4"}, vber.WithWait(10e9))
	if err != nil || v.Object != "video" || s.call(0).Header.Get("Prefer") != "wait=10" {
		t.Fatalf("%+v %v", v, err)
	}
	page, err := c.Videos.List(ctx, vber.VideoListParams{Limit: 1})
	if err != nil || page.Data[0].Object != "video" {
		t.Fatal(err)
	}
	if d, err := c.Videos.Delete(ctx, "task_1"); err != nil || !d.Deleted {
		t.Fatal(err)
	}
	_, _ = c.Videos.New(ctx, vber.VideoCreateParams{Model: "m", Prompt: "p", InputReferenceFile: &vber.FileData{Filename: "ref.png", ContentType: "image/png", Reader: strings.NewReader("png")}})
	if !bytes.Contains(s.call(3).Body, []byte(`name="input_reference"; filename="ref.png"`)) {
		t.Fatal("multipart reference")
	}
}

func TestFilesUpload(t *testing.T) {
	needFixtures(t)
	created := fixtureBody(t, "file_create")
	storage := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) { w.WriteHeader(200) })
	upload := created["upload"].(map[string]any)
	upload["url"] = storage.URL + "/up/x.png?X-Amz-Credential=vber%2F20261214%2Fus-east-1&X-Amz-Signature=abc"
	api := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
		if r.Method == http.MethodPost {
			writeJSON(w, 200, created)
			return
		}
		ready := map[string]any{}
		for k, v := range created {
			ready[k] = v
		}
		delete(ready, "upload")
		if i < 2 {
			ready["status"] = "pending"
		} else {
			ready["status"], ready["url"] = "ready", "http://api.test/v1/files/x"
		}
		writeJSON(w, 200, ready)
	})
	f, err := newClient(t, api).Files.Upload(ctx, "fox.png", "image/png", []byte("hello png"))
	if err != nil || f.Status != "ready" {
		t.Fatalf("%+v %v", f, err)
	}
	reg := api.json(t, 0)
	if reg["size"] != float64(9) || len(reg["sha256"].(string)) != 64 {
		t.Fatalf("register %v", reg)
	}
	put := storage.call(0)
	if put.Method != http.MethodPut || put.Header.Get("Authorization") != "" || string(put.Body) != "hello png" || put.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("put %+v", put)
	}
}

func TestUploadErrorHidesStorageBody(t *testing.T) {
	needFixtures(t)
	created := fixtureBody(t, "file_create")
	storage := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `<?xml version="1.0"?><Error><Code>AccessDenied</Code><BucketName>private-bucket</BucketName></Error>`)
	})
	created["upload"].(map[string]any)["url"] = storage.URL + "/up/x.png?X-Amz-Signature=abc"
	api := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) { writeJSON(w, 200, created) })
	_, err := newClient(t, api).Files.Upload(ctx, "x.png", "image/png", []byte("x"))
	var apiErr *vber.APIError
	if !errors.As(err, &apiErr) || !errors.Is(err, vber.ErrPermissionDenied) {
		t.Fatalf("class: %v", err)
	}
	if want := "could not upload the file: HTTP 403 to " + strings.TrimPrefix(storage.URL, "http://"); apiErr.Message != want || len(apiErr.Body) != 0 {
		t.Fatalf("message %q body %q", apiErr.Message, apiErr.Body)
	}
	if strings.Contains(err.Error(), "private-bucket") {
		t.Fatalf("%q leaks the bucket", err.Error())
	}
}
