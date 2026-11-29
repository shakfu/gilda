package compat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/shakfu/gilda/llm"
	"github.com/shakfu/gilda/llm/llmtest"
)

var turn = llmtest.SSE(
	"", `{"id":"c1","object":"chat.completion.chunk","created":1,"model":"local","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"think"}}]}`,
	"", `{"id":"c1","object":"chat.completion.chunk","created":1,"model":"local","choices":[{"index":0,"delta":{"content":"Hi"}}]}`,
	"", `{"id":"c1","object":"chat.completion.chunk","created":1,"model":"local","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_a","type":"function","function":{"name":"read","arguments":"{\"pa"}}]}}]}`,
	"", `{"id":"c1","object":"chat.completion.chunk","created":1,"model":"local","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"th\":\"a\"}"}}]}}]}`,
	"", `{"id":"c1","object":"chat.completion.chunk","created":1,"model":"local","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
	"", `{"id":"c1","object":"chat.completion.chunk","created":1,"model":"local","choices":[],"usage":{"prompt_tokens":50,"completion_tokens":7,"total_tokens":57}}`,
	"", `[DONE]`,
)

func TestStreamAssemblesChunksAndReasoning(t *testing.T) {
	srv := llmtest.New(t, turn)
	p := New("llamacpp", "", srv.URL)
	var reasoning strings.Builder
	req := llm.Request{Model: "local", System: "sys", MaxTokens: 100, Messages: []llm.Message{
		{Role: llm.User, Text: "hi"},
		{Role: llm.Assistant, Text: "earlier", Calls: []llm.ToolCall{{ID: "c0", Name: "bash", Arguments: `{"command":"ls"}`}}},
		{Role: llm.Tool, Results: []llm.ToolResult{{CallID: "c0", Content: "a.go"}}},
	}}
	resp, err := p.Stream(context.Background(), req, func(e llm.Event) {
		if e.Kind == llm.ReasoningDelta {
			reasoning.WriteString(e.Text)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if reasoning.String() != "think" {
		t.Fatalf("reasoning %q", reasoning.String())
	}
	m := resp.Message
	if m.Text != "Hi" || len(m.Calls) != 1 || m.Calls[0].Arguments != `{"path":"a"}` || resp.Stop != llm.StopToolUse {
		t.Fatalf("message %+v stop %q", m, resp.Stop)
	}
	if resp.Usage.Input != 50 || resp.Usage.Output != 7 {
		t.Fatalf("usage %+v", resp.Usage)
	}
	body := srv.Bodies[0]
	if llmtest.Get(body, "messages", 0, "role") != "system" ||
		llmtest.Get(body, "messages", 2, "tool_calls", 0, "function", "name") != "bash" ||
		llmtest.Get(body, "messages", 3, "role") != "tool" ||
		llmtest.Get(body, "stream_options", "include_usage") != true {
		t.Fatalf("body %v", body)
	}
}

func TestAStreamWithoutAFinishReasonIsAnError(t *testing.T) {
	srv := llmtest.New(t, llmtest.SSE("", `{"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"x"}}]}`, "", "[DONE]"))
	_, err := New("llamacpp", "", srv.URL).Stream(context.Background(), llm.Request{Model: "m", Messages: []llm.Message{{Role: llm.User, Text: "hi"}}}, func(llm.Event) {})
	if err == nil {
		t.Fatal("a cut stream was taken as complete")
	}
}

func TestContextOverflowIsReported(t *testing.T) {
	for body, want := range map[string]bool{
		`{"error":{"code":400,"message":"request (40000 tokens) exceeds the available context size (32768 tokens), try increasing it","type":"exceed_context_size_error"}}`: true,
		`{"error":{"code":"context_length_exceeded","message":"too long"}}`:                                                                                                 true,
		`{"error":{"code":400,"message":"bad tool schema"}}`:                                                                                                                false,
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, body)
		}))
		_, err := New("llamacpp", "", srv.URL).Stream(context.Background(), llm.Request{Model: "m", Messages: []llm.Message{{Role: llm.User, Text: "hi"}}}, func(llm.Event) {})
		srv.Close()
		if err == nil || errors.Is(err, llm.ErrContext) != want {
			t.Errorf("%s: err %v, want ErrContext %v", body, err, want)
		}
		// openai-go's Error omits the body; wrap restores the server's message.
		var msg struct{ Error struct{ Message string } }
		_ = json.Unmarshal([]byte(body), &msg)
		if err != nil && !strings.Contains(err.Error(), msg.Error.Message) {
			t.Errorf("error %q lacks the server's message %q", err, msg.Error.Message)
		}
	}
}

// A response cut off at the length limit may carry truncated arguments; the stop reason must
// say so, or the agent runs the call.
func TestLengthWinsOverToolCalls(t *testing.T) {
	srv := llmtest.New(t, llmtest.SSE(
		"", `{"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"a","type":"function","function":{"name":"write","arguments":"{\"pa"}}]}}]}`,
		"", `{"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{},"finish_reason":"length"}]}`,
		"", "[DONE]"))
	resp, err := New("llamacpp", "", srv.URL).Stream(context.Background(), llm.Request{Model: "m", Messages: []llm.Message{{Role: llm.User, Text: "hi"}}}, func(llm.Event) {})
	if err != nil || resp.Stop != llm.StopMaxTokens {
		t.Fatalf("stop %q err %v", resp.Stop, err)
	}
}

// A refusal or a filtered response must reach the agent as a refusal, not as a finished answer.
func TestRefusalsAndFilteredResponsesStopAsRefusals(t *testing.T) {
	const chunk = `{"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":%s,"finish_reason":%s}]}`
	cases := map[string]struct{ delta, finish, text string }{
		"refusal":        {`{"refusal":"No."}`, `"stop"`, "No."},
		"content filter": {`{"tool_calls":[{"index":0,"id":"a","type":"function","function":{"name":"write","arguments":"{\"pa"}}]}`, `"content_filter"`, ""},
	}
	for name, c := range cases {
		srv := llmtest.New(t, llmtest.SSE("", fmt.Sprintf(chunk, c.delta, c.finish), "", "[DONE]"))
		var streamed strings.Builder
		resp, err := New("llamacpp", "", srv.URL).Stream(context.Background(), llm.Request{Model: "m", Messages: []llm.Message{{Role: llm.User, Text: "hi"}}}, func(e llm.Event) {
			if e.Kind == llm.TextDelta {
				streamed.WriteString(e.Text)
			}
		})
		if err != nil || resp.Stop != llm.StopRefusal || resp.Message.Text != c.text || streamed.String() != c.text {
			t.Errorf("%s: stop %q text %q streamed %q err %v", name, resp.Stop, resp.Message.Text, streamed.String(), err)
		}
	}
}

// Chat Completions takes images only from the user, so they follow the tool messages.
func TestToolResultImagesAreSent(t *testing.T) {
	srv := llmtest.New(t, turn)
	req := llm.Request{Model: "local", MaxTokens: 10, Messages: llmtest.ImageHistory("call_a")}
	if _, err := New("llamacpp", "", srv.URL).Stream(context.Background(), req, func(llm.Event) {}); err != nil {
		t.Fatal(err)
	}
	msgs := llmtest.Get(srv.Bodies[0], "messages")
	if llmtest.Get(msgs, 2, "role") != "tool" || llmtest.Get(msgs, 3, "role") != "user" ||
		llmtest.Get(msgs, 3, "content", 0, "text") != llm.ImagesIntro || llmtest.Get(msgs, 3, "content", 1, "image_url", "url") != llmtest.PNGDataURL {
		t.Fatalf("messages %v", msgs)
	}
	// A result without images adds no user message.
	srv = llmtest.New(t, turn)
	h := llmtest.ImageHistory("call_a")
	h[2].Results[0].Images = nil
	if _, err := New("llamacpp", "", srv.URL).Stream(context.Background(), llm.Request{Model: "local", Messages: h}, func(llm.Event) {}); err != nil {
		t.Fatal(err)
	}
	if n := len(llmtest.Get(srv.Bodies[0], "messages").([]any)); n != 3 {
		t.Fatalf("%d messages", n)
	}
}

// A malformed call is replayed with empty arguments, so the server does not fail on it.
func TestMalformedArgumentsAreReplayedAsAnEmptyObject(t *testing.T) {
	srv := llmtest.New(t, turn)
	h := []llm.Message{
		{Role: llm.User, Text: "hi"},
		{Role: llm.Assistant, Calls: []llm.ToolCall{{ID: "call_a", Name: "edit", Arguments: "{\"old_string\":\"a\tb\"}"}}},
		{Role: llm.Tool, Results: []llm.ToolResult{{CallID: "call_a", Content: "invalid arguments", IsError: true}}},
	}
	if _, err := New("llamacpp", "", srv.URL).Stream(context.Background(), llm.Request{Model: "local", Messages: h}, func(llm.Event) {}); err != nil {
		t.Fatal(err)
	}
	if got := llmtest.Get(srv.Bodies[0], "messages", 1, "tool_calls", 0, "function", "arguments"); got != "{}" {
		t.Fatalf("arguments %v", got)
	}
}

// llama-server sends an SSE comment as a keep-alive while it reads a long prompt. openai-go
// before v3.51.0 dispatched it as an empty event and failed with "unexpected end of JSON input".
func TestAKeepAliveCommentIsIgnored(t *testing.T) {
	srv := llmtest.New(t, ":\n\n"+turn)
	resp, err := New("llamacpp", "", srv.URL).Stream(context.Background(), llm.Request{Model: "local", Messages: []llm.Message{{Role: llm.User, Text: "hi"}}}, func(llm.Event) {})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Message.Text != "Hi" {
		t.Fatalf("text %q", resp.Message.Text)
	}
}

func TestUserPartsAndSamplingAreSent(t *testing.T) {
	srv := llmtest.New(t, turn)
	req := llmtest.Sampling(llm.Request{Model: "local", Messages: []llm.Message{llmtest.PartsMessage()}, Tools: []llm.ToolSpec{{Name: "read"}}})
	if _, err := New("llamacpp", "", srv.URL).Stream(context.Background(), req, func(llm.Event) {}); err != nil {
		t.Fatal(err)
	}
	b := srv.Bodies[0]
	c := llmtest.Get(b, "messages", 0, "content")
	if llmtest.Get(c, 0, "text") != "compare" || llmtest.Get(c, 1, "text") != "these" ||
		llmtest.Get(c, 2, "image_url", "url") != llmtest.PNGDataURL ||
		llmtest.Get(c, 3, "type") != "file" || llmtest.Get(c, 3, "file", "file_data") != llmtest.PDFDataURL || llmtest.Get(c, 3, "file", "filename") != "a.pdf" {
		t.Fatalf("content %v", c)
	}
	if b["temperature"] != 0.5 || b["top_p"] != 0.9 || llmtest.Get(b, "stop", 0) != "END" ||
		llmtest.Get(b, "tool_choice", "type") != "function" || llmtest.Get(b, "tool_choice", "function", "name") != "read" {
		t.Fatalf("body %v", b)
	}
	srv = llmtest.New(t, turn)
	req = llm.Request{Model: "local", Messages: []llm.Message{{Role: llm.User, Text: "hi"}}, ToolChoice: "none"}
	if _, err := New("llamacpp", "", srv.URL).Stream(context.Background(), req, func(llm.Event) {}); err != nil {
		t.Fatal(err)
	}
	if b := srv.Bodies[0]; b["tool_choice"] != "none" || llmtest.Get(b, "messages", 0, "content") != "hi" {
		t.Fatalf("body %v", b)
	}
}

func TestZeroMaxTokensLeavesTheDefault(t *testing.T) {
	srv := llmtest.New(t, turn)
	if _, err := New("llamacpp", "", srv.URL).Stream(context.Background(), llm.Request{Model: "local", Messages: []llm.Message{{Role: llm.User, Text: "hi"}}}, func(llm.Event) {}); err != nil {
		t.Fatal(err)
	}
	if v, ok := srv.Bodies[0]["max_tokens"]; ok {
		t.Fatalf("max_tokens sent as %v", v)
	}
}
