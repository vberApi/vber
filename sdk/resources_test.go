package vber_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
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

func TestQuoteChargeBasisAndMaxCostEstimate(t *testing.T) {
	needFixtures(t)
	s := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
		if r.URL.Path == "/v1/tasks" {
			write(w, fixture(t, "task_quote"))
			return
		}
		write(w, fixture(t, "chat_quote"))
	})
	c := newClient(t, s)
	q, err := c.Tasks.Quote(ctx, vber.TaskCreateParams{Model: "v", Input: map[string]any{"prompt": "x"}, MaxCostEstimate: "5.0000"})
	if err != nil || q.ChargeBasis != "actual_usage" || q.MaxCostEstimate == nil || *q.MaxCostEstimate != "5.0000" {
		t.Fatalf("%+v %v", q, err)
	}
	if got := s.json(t, 0); got["max_cost_estimate"] != "5.0000" || got["dry_run"] != true {
		t.Fatalf("%v", got)
	}
	q, err = c.Chat.Completions.Quote(ctx, vber.ChatCompletionParams{Model: "dev-chat", Messages: msgs})
	if err != nil || q.MaxCostEstimate != nil {
		t.Fatalf("%+v %v", q, err)
	}
	if _, set := s.json(t, 1)["max_cost_estimate"]; set {
		t.Fatal("an empty MaxCostEstimate is not sent")
	}
}

func TestMaxCostEstimateReachesEveryBillableCall(t *testing.T) {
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
	_, err := c.Chat.Completions.New(ctx, vber.ChatCompletionParams{Model: "m", Messages: msgs, MaxCostEstimate: capUSD})
	must(err)
	st, err := c.Chat.Completions.NewStreaming(ctx, vber.ChatCompletionParams{Model: "m", Messages: msgs, MaxCostEstimate: capUSD})
	must(err)
	_, err = st.FinalCompletion()
	must(err)
	_, err = c.Embeddings.New(ctx, vber.EmbeddingParams{Model: "e", Input: "x", MaxCostEstimate: capUSD})
	must(err)
	_, err = c.Images.Generate(ctx, vber.ImageGenerateParams{Model: "i", Prompt: "x", MaxCostEstimate: capUSD})
	must(err)
	_, err = c.Images.Edit(ctx, vber.ImageEditParams{Model: "i", Prompt: "x", Image: []string{"https://example.com/a.png"}, MaxCostEstimate: capUSD})
	must(err)
	_, err = c.Images.Edit(ctx, vber.ImageEditParams{Model: "i", Prompt: "x", ImageFiles: []vber.FileData{file()}, MaxCostEstimate: capUSD})
	must(err)
	audio, err := c.Audio.Speech.New(ctx, vber.SpeechParams{Model: "s", Input: "x", Voice: "v", MaxCostEstimate: capUSD})
	must(err)
	_, _ = audio.Bytes()
	_, err = c.Audio.Transcriptions.New(ctx, vber.TranscriptionParams{Model: "t", File: file(), MaxCostEstimate: capUSD})
	must(err)
	_, err = c.Tasks.New(ctx, vber.TaskCreateParams{Model: "v", Input: map[string]any{"prompt": "x"}, MaxCostEstimate: capUSD})
	must(err)
	_, err = c.Videos.New(ctx, vber.VideoCreateParams{Model: "v", Prompt: "x", MaxCostEstimate: capUSD})
	must(err)
	_, err = c.Videos.New(ctx, vber.VideoCreateParams{Model: "v", Prompt: "x", InputReferenceFile: vber.Ptr(file()), MaxCostEstimate: capUSD})
	must(err)
	_, err = c.Messages.New(ctx, vber.MessageParams{Model: "m", MaxTokens: 8, Messages: []map[string]any{{"role": "user", "content": "x"}}, MaxCostEstimate: capUSD})
	must(err)
	_, err = c.Responses.New(ctx, vber.ResponseParams{Model: "m", Input: "x", MaxCostEstimate: capUSD})
	must(err)
	if s.count() != 13 {
		t.Fatalf("%d calls", s.count())
	}
	for i := 0; i < s.count(); i++ {
		call := s.call(i)
		if strings.HasPrefix(call.Header.Get("Content-Type"), "multipart/form-data") {
			if !bytes.Contains(call.Body, []byte("name=\"max_cost_estimate\"\r\n\r\n"+capUSD+"\r\n")) {
				t.Errorf("%s multipart lacks max_cost_estimate", call.Path)
			}
		} else if s.json(t, i)["max_cost_estimate"] != capUSD {
			t.Errorf("%s JSON lacks max_cost_estimate: %s", call.Path, call.Body)
		}
	}
}

func TestMaxCostEstimateExceededIsTypedAndNotRetried(t *testing.T) {
	needFixtures(t)
	s := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
		write(w, fixture(t, "error_402_max_cost_estimate"))
	})
	c := newClient(t, s, vber.WithMaxRetries(2))
	_, err := c.Images.Generate(ctx, vber.ImageGenerateParams{Model: "i", Prompt: "x", MaxCostEstimate: "0.0001"})
	var apiErr *vber.APIError
	if !errors.As(err, &apiErr) || !errors.Is(err, vber.ErrMaxCostEstimateExceeded) || !errors.Is(err, vber.ErrBilling) {
		t.Fatalf("%T %v", err, err)
	}
	if apiErr.Status != 402 || apiErr.Code != "max_cost_estimate_exceeded" || apiErr.Param != "max_cost_estimate" || s.count() != 1 {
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
	// The quote stays beside the charge once the task is terminal; no max_cost_estimate was set.
	// It is an estimate, not a cap, so the charge may differ from it.
	if task.Cost == nil || task.CostEstimate == nil || task.MaxCostEstimate != nil {
		t.Fatalf("finished task cost %v estimate %v max_cost_estimate %v", task.Cost, task.CostEstimate, task.MaxCostEstimate)
	}
	capped := map[string]any{}
	for k, v := range done {
		capped[k] = v
	}
	capped["max_cost_estimate"] = "0.5000"
	m := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) { writeJSON(w, 200, capped) })
	if got, err := newClient(t, m).Tasks.Get(ctx, "task_1"); err != nil || got.MaxCostEstimate == nil || *got.MaxCostEstimate != "0.5000" {
		t.Fatalf("max_cost_estimate %v %v", got, err)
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
	task := &vber.Task{ID: "task_1", Status: vber.TaskSucceeded, Output: map[string]any{"thumbnail_url": cdn.URL + "/t.jpg", "last_frame_url": cdn.URL + "/t.jpg", "video_url": cdn.URL + "/v.mp4"}}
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

func TestFilesListUpdateDeleteUsage(t *testing.T) {
	needFixtures(t)
	list, updated, deleted, usage := fixture(t, "file_list"), fixture(t, "file_update"), fixture(t, "file_delete"), fixture(t, "file_usage")
	s := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
		switch {
		case r.Method == http.MethodPatch:
			write(w, updated)
		case r.Method == http.MethodDelete:
			write(w, deleted)
		case r.URL.Path == "/v1/files/usage":
			write(w, usage)
		case r.URL.Query().Get("cursor") != "":
			writeJSON(w, 200, map[string]any{"object": "list", "data": []any{map[string]any{"id": "file_last", "object": "file", "expires_at": 1797900000}}, "next_cursor": nil})
		default:
			write(w, list)
		}
	})
	c := newClient(t, s)
	page, err := c.Files.List(ctx, vber.FileListParams{Limit: 2, Folder: vber.Ptr(""), Recursive: true, Type: "image", Tag: "reference", Q: "fox"})
	if err != nil || page.Object != "list" || len(page.Data) != 2 || page.NextCursor == nil || page.Meta().RequestID == "" {
		t.Fatalf("%+v %v", page, err)
	}
	got := s.call(0)
	if got.Method != http.MethodGet || got.Path != "/v1/files" || len(got.Query) != 6 || got.Query["limit"][0] != "2" || got.Query["recursive"][0] != "true" ||
		got.Query["type"][0] != "image" || got.Query["tag"][0] != "reference" || got.Query["q"][0] != "fox" {
		t.Fatalf("list request %+v", got)
	}
	// The top level is asked for with an empty folder; without Folder the member is not sent.
	if v, ok := got.Query["folder"]; !ok || v[0] != "" {
		t.Fatalf("folder %v", got.Query)
	}
	fox, clip := page.Data[0], page.Data[1]
	if fox.Purpose != vber.FilePurposeLibrary || fox.Folder != "characters/fox" || len(fox.Tags) != 1 || fox.Tags[0] != "reference" || len(fox.SHA256) != 64 ||
		fox.ExpiresAt != nil || fox.Media == nil || fox.Media.Width != 8 || fox.Media.Height != 8 || fox.Media.FPS != 0 {
		t.Fatalf("file %+v", fox)
	}
	if clip.Folder != "" || len(clip.Tags) != 0 || clip.Media.DurationSeconds != 4 || clip.Media.FPS != 24 || clip.Size != 1048576 {
		t.Fatalf("file %+v", clip)
	}

	var ids []string
	for f, err := range c.Files.ListAll(ctx, vber.FileListParams{Limit: 2}) {
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, f.ID)
		if f.ID == "file_last" && (f.ExpiresAt == nil || *f.ExpiresAt != 1797900000) {
			t.Fatalf("expires_at %v", f.ExpiresAt)
		}
	}
	if len(ids) != 3 || ids[2] != "file_last" || s.count() != 3 {
		t.Fatalf("ids %v after %d requests", ids, s.count())
	}
	if _, sent := s.call(1).Query["folder"]; sent || len(s.call(1).Query["cursor"]) != 0 || s.call(2).Query["cursor"][0] != *page.NextCursor || s.call(2).Query["limit"][0] != "2" {
		t.Fatalf("pages %+v %+v", s.call(1).Query, s.call(2).Query)
	}

	f, err := c.Files.Update(ctx, fox.ID, vber.FileUpdateParams{Filename: "fox-front.png", Folder: vber.Ptr("characters/approved"), Tags: []string{"reference", "approved"}})
	if err != nil || f.Filename != "fox-front.png" || f.Folder != "characters/approved" || len(f.Tags) != 2 {
		t.Fatalf("%+v %v", f, err)
	}
	if got := s.call(3); got.Method != http.MethodPatch || got.Path != "/v1/files/"+fox.ID || len(s.json(t, 3)) != 3 {
		t.Fatalf("update %+v %s", got, got.Body)
	}
	// Only the members that are set are sent; the top level and no tags are sendable.
	for i, tc := range []struct {
		p    vber.FileUpdateParams
		want string
	}{
		{vber.FileUpdateParams{Filename: "a.png"}, `{"filename":"a.png"}`},
		{vber.FileUpdateParams{Folder: vber.Ptr("")}, `{"folder":""}`},
		{vber.FileUpdateParams{Tags: []string{}}, `{"tags":[]}`},
	} {
		if _, err := c.Files.Update(ctx, fox.ID, tc.p); err != nil || string(s.call(4+i).Body) != tc.want {
			t.Fatalf("update sent %s, want %s (%v)", s.call(4+i).Body, tc.want, err)
		}
	}

	d, err := c.Files.Delete(ctx, fox.ID)
	if err != nil || !d.Deleted || d.Object != "file.deleted" || d.ID != fox.ID {
		t.Fatalf("%+v %v", d, err)
	}
	if got := s.call(7); got.Method != http.MethodDelete || got.Path != "/v1/files/"+fox.ID {
		t.Fatalf("delete %+v", got)
	}
	u, err := c.Files.Usage(ctx)
	if err != nil || u.Object != "file.usage" || u.BytesUsed != 1048644 || u.BytesLimit != 1073741824 || u.Files != 2 || len(u.Folders) != 2 {
		t.Fatalf("%+v %v", u, err)
	}
	if top, sub := u.Folders[0], u.Folders[1]; top.Path != "" || top.Bytes != 1048576 || sub.Path != "characters/fox" || sub.Files != 1 || sub.Bytes != 68 {
		t.Fatalf("folders %+v", u.Folders)
	}
	if got := s.call(8); got.Method != http.MethodGet || got.Path != "/v1/files/usage" {
		t.Fatalf("usage %+v", got)
	}
	if !u.Enabled || u.EnabledAt == nil || *u.EnabledAt != 1797816000 || u.MinPaid != "10.0000" || u.Paid != "25.0000" || !u.Eligible {
		t.Fatalf("access %+v", u)
	}
}

func TestFilesEnable(t *testing.T) {
	needFixtures(t)
	opened := fixture(t, "file_enable")
	s := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) { write(w, opened) })
	u, err := newClient(t, s).Files.Enable(ctx)
	if err != nil || u.Object != "file.usage" || !u.Enabled || u.EnabledAt == nil || *u.EnabledAt != 1797816000 || !u.Eligible || u.MinPaid != vber.Money("10.0000") || u.Files != 0 {
		t.Fatalf("%+v %v", u, err)
	}
	if got := s.call(0); got.Method != http.MethodPost || got.Path != "/v1/files/enable" || len(got.Body) != 0 {
		t.Fatalf("enable %+v", got)
	}
	if u.Meta().RequestID == "" {
		t.Fatal("no request id")
	}

	// Not paid enough in total: refused, and the message names both amounts.
	refused := fixture(t, "error_400_library_not_eligible")
	no := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) { write(w, refused) })
	_, err = newClient(t, no).Files.Enable(ctx)
	var apiErr *vber.APIError
	if !errors.As(err, &apiErr) || !errors.Is(err, vber.ErrBadRequest) || apiErr.Code != "invalid_parameter" || apiErr.Param != "" || !strings.Contains(apiErr.Message, "$10.0000 in total") {
		t.Fatalf("%v", err)
	}
}

// Opening the library is the account's own act: an upload to a library that is not open fails
// with the server's answer and sends nothing else.
func TestUploadNeverOpensTheLibrary(t *testing.T) {
	needFixtures(t)
	closed := fixture(t, "error_400_library_not_open")
	api := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) { write(w, closed) })
	_, err := newClient(t, api).Files.UploadWith(ctx, vber.FileUploadParams{Filename: "fox.png", ContentType: "image/png", Data: []byte("test"), Purpose: vber.FilePurposeLibrary})
	var apiErr *vber.APIError
	if !errors.As(err, &apiErr) || !errors.Is(err, vber.ErrBadRequest) || apiErr.Code != "invalid_parameter" || apiErr.Param != "purpose" {
		t.Fatalf("%v", err)
	}
	if api.count() != 1 || api.call(0).Path != "/v1/files" {
		t.Fatalf("%d requests, first %+v", api.count(), api.call(0))
	}
}

func TestFilesDownloadContent(t *testing.T) {
	needFixtures(t)
	redirect := fixture(t, "file_content")
	storage := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("\x89PNG bytes"))
	})
	// The recorded redirect, pointed at the test's storage host.
	loc, err := url.Parse(redirect.Headers["Location"])
	if err != nil {
		t.Fatal(err)
	}
	redirect.Headers["Location"] = storage.URL + loc.RequestURI()
	api := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) { write(w, redirect) })
	b, err := newClient(t, api, vber.WithHeader("X-Secret", "s")).Files.DownloadContent(ctx, "file_01MAB3PDGVF13BC6QRF30W7B7G")
	if err != nil {
		t.Fatal(err)
	}
	if data, err := b.Bytes(); err != nil || string(data) != "\x89PNG bytes" || b.ContentType != "image/png" {
		t.Fatalf("%q %v", data, err)
	}
	if got := api.call(0); got.Path != "/v1/files/file_01MAB3PDGVF13BC6QRF30W7B7G/content" || got.Header.Get("Authorization") != "Bearer "+testKey || got.Header.Get("X-Secret") != "s" {
		t.Fatalf("API request %+v", got)
	}
	got := storage.call(0)
	if got.Path != loc.Path || got.Query["X-Amz-Signature"][0] != loc.Query().Get("X-Amz-Signature") {
		t.Fatalf("storage request %+v", got)
	}
	if h := got.Header; h.Get("Authorization") != "" || h.Get("X-Secret") != "" || h.Get("Idempotency-Key") != "" {
		t.Fatalf("storage got %v", h)
	}

	// No redirect: a bare 404, the API's own 404, and an answer that is not a redirect at all.
	var apiErr *vber.APIError
	bare := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) { w.WriteHeader(http.StatusNotFound) })
	_, err = newClient(t, bare).Files.DownloadContent(ctx, "file_x")
	if !errors.As(err, &apiErr) || !errors.Is(err, vber.ErrNotFound) || apiErr.Status != 404 || apiErr.Message != "no content for this file" {
		t.Fatalf("bare 404: %v", err)
	}
	missing := fixture(t, "error_404_task")
	own := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) { write(w, missing) })
	_, err = newClient(t, own).Files.DownloadContent(ctx, "file_x")
	if !errors.As(err, &apiErr) || !errors.Is(err, vber.ErrNotFound) || apiErr.Code != "resource_not_found" {
		t.Fatalf("API 404: %v", err)
	}
	plain := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) { writeJSON(w, 200, map[string]any{}) })
	_, err = newClient(t, plain).Files.DownloadContent(ctx, "file_x")
	if !errors.As(err, &apiErr) || errors.Is(err, vber.ErrNotFound) || apiErr.Message != "expected a redirect to the file, got HTTP 200" {
		t.Fatalf("no redirect: %v", err)
	}
	if storage.count() != 1 {
		t.Fatalf("storage saw %d requests", storage.count())
	}
}

func TestFilesLibraryCreateAndUpload(t *testing.T) {
	needFixtures(t)
	created := fixtureBody(t, "file_create_library")
	storage := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) { w.WriteHeader(200) })
	created["upload"].(map[string]any)["url"] = storage.URL + "/uploads/fox.png?X-Amz-Signature=abc"
	ready := fixtureBody(t, "file_create_duplicate")
	api := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
		if r.Method == http.MethodPost {
			writeJSON(w, 200, created)
			return
		}
		writeJSON(w, 200, ready)
	})
	c := newClient(t, api)
	sum := "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08" // SHA-256 of "test"
	f, err := c.Files.New(ctx, vber.FileCreateParams{Filename: "fox.png", ContentType: "image/png", Size: 68, SHA256: sum,
		Purpose: vber.FilePurposeLibrary, Folder: "characters/fox", Tags: []string{"reference"}})
	if err != nil || f.Status != "pending" || f.Upload == nil || f.ExpiresAt != nil || f.URL != nil || f.Purpose != "library" {
		t.Fatalf("%+v %v", f, err)
	}
	want := map[string]any{"filename": "fox.png", "content_type": "image/png", "size": float64(68), "sha256": sum,
		"purpose": "library", "folder": "characters/fox", "tags": []any{"reference"}}
	if got := api.json(t, 0); !reflect.DeepEqual(got, want) {
		t.Fatalf("create sent %v", got)
	}

	f, err = c.Files.UploadWith(ctx, vber.FileUploadParams{Filename: "fox.png", ContentType: "image/png", Data: []byte("test"),
		Purpose: vber.FilePurposeLibrary, Folder: "characters/fox", Tags: []string{"reference"}})
	if err != nil || f.Status != "ready" || f.Media == nil || f.ExpiresAt != nil {
		t.Fatalf("%+v %v", f, err)
	}
	want["size"] = float64(4)
	if got := api.json(t, 1); !reflect.DeepEqual(got, want) {
		t.Fatalf("upload registered %v", got)
	}
	put := storage.call(0)
	if put.Method != http.MethodPut || put.Header.Get("Authorization") != "" || string(put.Body) != "test" || put.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("put %+v", put)
	}
	if api.count() != 3 || api.call(2).Method != http.MethodGet || api.call(2).Path != "/v1/files/"+f.ID {
		t.Fatalf("%d API requests", api.count())
	}
}

func TestFilesUploadDeduplicated(t *testing.T) {
	needFixtures(t)
	duplicate := fixture(t, "file_create_duplicate")
	api := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) { write(w, duplicate) })
	c := newClient(t, api)
	f, err := c.Files.UploadWith(ctx, vber.FileUploadParams{Filename: "fox.png", ContentType: "image/png", Data: []byte("test"), Purpose: vber.FilePurposeLibrary})
	if err != nil || f.Status != "ready" || f.Upload != nil || f.ID != "file_01MAB3PDGVF13BC6QRF30W7B7G" || f.URL == nil {
		t.Fatalf("%+v %v", f, err)
	}
	// The library already holds the bytes: the POST only, no PUT and no GET.
	if api.count() != 1 || api.call(0).Method != http.MethodPost {
		t.Fatalf("%d requests", api.count())
	}
	// A one-off input without upload instructions is still an error.
	if _, err := c.Files.Upload(ctx, "fox.png", "image/png", []byte("test")); err == nil || !strings.Contains(err.Error(), "no upload instructions") {
		t.Fatalf("one-off without upload: %v", err)
	}
	// A library file that is not ready yet is waited for, without a PUT.
	pending := fixtureBody(t, "file_create_duplicate")
	pending["status"] = "pending"
	waited := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
		if r.Method == http.MethodPost {
			writeJSON(w, 200, pending)
			return
		}
		write(w, duplicate)
	})
	f, err = newClient(t, waited).Files.UploadWith(ctx, vber.FileUploadParams{Filename: "fox.png", ContentType: "image/png", Data: []byte("test"), Purpose: vber.FilePurposeLibrary})
	if err != nil || f.Status != "ready" || waited.count() != 2 || waited.call(1).Method != http.MethodGet {
		t.Fatalf("%+v %v after %d requests", f, err, waited.count())
	}
}

func TestOneOffUploadSendsNoLibraryMembers(t *testing.T) {
	needFixtures(t)
	created := fixtureBody(t, "file_create")
	storage := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) { w.WriteHeader(200) })
	created["upload"].(map[string]any)["url"] = storage.URL + "/up/x.png"
	api := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
		if r.Method == http.MethodGet {
			created["status"] = "ready"
		}
		writeJSON(w, 200, created)
	})
	f, err := newClient(t, api).Files.Upload(ctx, "fox.png", "image/png", []byte("hello png"))
	if err != nil || f.ExpiresAt == nil || *f.ExpiresAt == 0 {
		t.Fatalf("%+v %v", f, err)
	}
	body := api.json(t, 0)
	if len(body) != 4 {
		t.Fatalf("register %v", body)
	}
	for _, k := range []string{"purpose", "folder", "tags"} {
		if _, sent := body[k]; sent {
			t.Fatalf("a one-off upload sent %q: %v", k, body)
		}
	}
}

func TestLibraryFullIsBadRequest(t *testing.T) {
	needFixtures(t)
	full := fixture(t, "error_400_library_full")
	api := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) { write(w, full) })
	_, err := newClient(t, api).Files.UploadWith(ctx, vber.FileUploadParams{Filename: "fox.png", ContentType: "image/png", Data: []byte("test"), Purpose: vber.FilePurposeLibrary})
	var apiErr *vber.APIError
	if !errors.As(err, &apiErr) || !errors.Is(err, vber.ErrBadRequest) || apiErr.Status != 400 || apiErr.Code != "invalid_parameter" || apiErr.Param != "size" {
		t.Fatalf("%v", err)
	}
	if api.count() != 1 {
		t.Fatalf("%d requests", api.count())
	}
}
