// Package llm holds the provider-independent conversation model and the Provider interface.
//
// History is neutral, but each assistant message also keeps the provider's own payload in
// Native: Anthropic thinking blocks with signatures, OpenAI Responses reasoning items with
// encrypted content, OpenRouter reasoning_details. A provider replays Native when it produced
// it for the same model, so nothing is lost in translation; after a switch it rebuilds the
// message from the neutral fields and the reasoning is dropped.
package llm

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
)

type Role string

const (
	User      Role = "user"
	Assistant Role = "assistant"
	// Tool carries every result for one assistant message. Anthropic requires them in a single
	// user message; splitting them teaches the model to stop calling tools in parallel.
	Tool Role = "tool"
)

type ToolCall struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Arguments is the raw JSON object the model streamed.
	Arguments string `json:"arguments"`
}

type ToolResult struct {
	CallID  string `json:"call_id"`
	Content string `json:"content"`
	IsError bool   `json:"is_error,omitempty"`
	// Images follow Content, for a model that accepts images; see Request.
	Images []Image `json:"images,omitempty"`
}

// ImagesIntro introduces the user message that carries tool results' images for an API that
// takes images only from the user.
const ImagesIntro = "Images returned by the tool calls above, in order:"

// Image is a picture a tool returned.
type Image struct {
	// MediaType is image/png, image/jpeg, image/gif or image/webp.
	MediaType string `json:"media_type"`
	Data      []byte `json:"data"`
}

// DataURL encodes the image as a data: URL, as chat APIs take it.
func (i Image) DataURL() string {
	return "data:" + i.MediaType + ";base64," + base64.StdEncoding.EncodeToString(i.Data)
}

// Base64 encodes the image's data.
func (i Image) Base64() string { return base64.StdEncoding.EncodeToString(i.Data) }

type Message struct {
	Role Role   `json:"role"`
	Text string `json:"text,omitempty"`
	// Parts follow Text in a user message. Leave Text empty to place text among them.
	Parts   []Part       `json:"parts,omitempty"`
	Calls   []ToolCall   `json:"calls,omitempty"`
	Results []ToolResult `json:"results,omitempty"`
	Native  *Native      `json:"-"`
}

type PartKind string

const (
	PartText  PartKind = "text"
	PartImage PartKind = "image"
	// PartDocument is a PDF. Send other documents as text.
	PartDocument PartKind = "document"
)

// Part is one block of a user message: text, an image or a PDF.
type Part struct {
	Kind PartKind `json:"kind"`
	Text string   `json:"text,omitempty"`
	// MediaType is image/png, image/jpeg, image/gif or image/webp for an image, and
	// application/pdf for a document.
	MediaType string `json:"media_type,omitempty"`
	Data      []byte `json:"data,omitempty"`
	// Name is a document's file name, sent where the API takes one.
	Name string `json:"name,omitempty"`
}

// Base64 encodes the part's data.
func (p Part) Base64() string { return base64.StdEncoding.EncodeToString(p.Data) }

// DataURL encodes the part's data as a data: URL.
func (p Part) DataURL() string { return "data:" + p.MediaType + ";base64," + p.Base64() }

var imageTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

// Check reports a part no adapter can send, before any request is made.
func (p Part) Check() error {
	switch p.Kind {
	case PartText:
		if p.Text == "" {
			return errors.New("text part is empty")
		}
		return nil
	case PartImage:
		if !imageTypes[p.MediaType] {
			return fmt.Errorf("image part has media type %q; want image/png, image/jpeg, image/gif or image/webp", p.MediaType)
		}
	case PartDocument:
		if p.MediaType != "application/pdf" {
			return fmt.Errorf("document part has media type %q; send documents other than PDF as text", p.MediaType)
		}
	default:
		return fmt.Errorf("unknown part kind %q", p.Kind)
	}
	if len(p.Data) == 0 {
		return fmt.Errorf("%s part has no data", p.Kind)
	}
	return nil
}

// Native is a provider's own representation of an assistant message.
type Native struct {
	Provider string
	Model    string
	Data     any
}

// NativeCodec saves and restores the Native payloads of one adapter, so a resumed session
// replays its reasoning.
type NativeCodec interface {
	Encode(data any) (json.RawMessage, error)
	Decode(raw json.RawMessage) (any, error)
}

// NativeFor returns the payload when it was produced by this provider and model.
func (m Message) NativeFor(provider, model string) (any, bool) {
	if m.Native == nil || m.Native.Provider != provider || m.Native.Model != model {
		return nil, false
	}
	return m.Native.Data, true
}

type ToolSpec struct {
	Name        string
	Description string
	// Schema is a JSON Schema object with "properties" and "required".
	Schema map[string]any
}

// Properties and Required split Schema for SDKs that take them separately.
func (t ToolSpec) Properties() map[string]any {
	p, _ := t.Schema["properties"].(map[string]any)
	return p
}

// A schema written in Go holds []string; one decoded from JSON holds []any.
func (t ToolSpec) Required() []string {
	switch r := t.Schema["required"].(type) {
	case []string:
		return r
	case []any:
		out := make([]string, 0, len(r))
		for _, v := range r {
			if s, ok := v.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// Request is one round-trip. Tool results carry images only when the model accepts them; the
// agent strips them otherwise.
type Request struct {
	Model    string
	System   string
	Messages []Message
	Tools    []ToolSpec
	// MaxTokens caps one response. Zero leaves the provider default; Anthropic has none and
	// rejects the request.
	MaxTokens int64
	// Effort is "", "low", "medium", "high", "xhigh" or "max". Empty leaves the model default.
	Effort string
	// SessionID keys prompt caching and sticky routing where the provider supports it.
	SessionID string
	// Temperature and TopP are nil for the model default. A model may reject them, as Anthropic
	// models do with extended thinking; the API's error is returned.
	Temperature *float64
	TopP        *float64
	// Stop ends a response at any of these strings. The OpenAI Responses API has no such field,
	// so the openai adapter refuses a request that sets it.
	Stop []string
	// ToolChoice is "", "auto", "none", "required", or the name of one tool to call. Empty
	// leaves the provider default.
	ToolChoice string
}

// Check reports a request no adapter can send: a malformed part, or a ToolChoice that names no
// tool in Tools.
func (r Request) Check() error {
	for _, m := range r.Messages {
		for _, p := range m.Parts {
			if err := p.Check(); err != nil {
				return err
			}
		}
	}
	switch r.ToolChoice {
	case "", "auto", "none", "required":
		return nil
	}
	for _, t := range r.Tools {
		if t.Name == r.ToolChoice {
			return nil
		}
	}
	return fmt.Errorf("tool choice %q names no offered tool", r.ToolChoice)
}

type Usage struct {
	// Input counts every prompt token, cached or not.
	Input      int64 `json:"input_tokens"`
	Output     int64 `json:"output_tokens"`
	CacheRead  int64 `json:"cache_read_tokens"`
	CacheWrite int64 `json:"cache_write_tokens"`
	// Cost is USD, nil when unknown. Estimated is set when it comes from a price list.
	Cost      *float64 `json:"cost"`
	Estimated bool     `json:"cost_estimated"`
}

// Add accumulates u into s. A cost stays nil until some part reports one.
func (s *Usage) Add(u Usage) {
	s.Input += u.Input
	s.Output += u.Output
	s.CacheRead += u.CacheRead
	s.CacheWrite += u.CacheWrite
	if u.Cost != nil {
		c := *u.Cost
		if s.Cost != nil {
			c += *s.Cost
		}
		s.Cost = &c
	}
	s.Estimated = s.Estimated || u.Estimated
}

type StopReason string

const (
	StopEnd       StopReason = "end"
	StopToolUse   StopReason = "tool_use"
	StopMaxTokens StopReason = "max_tokens"
	StopRefusal   StopReason = "refusal"
)

type Response struct {
	Message Message
	Usage   Usage
	Stop    StopReason
}

type EventKind int

const (
	TextDelta EventKind = iota
	ReasoningDelta
	// ToolStart fires when the model opens a call, before its arguments stream.
	ToolStart
)

type Event struct {
	Kind EventKind
	Text string
}

type Model struct {
	ID      string
	Context int64
	// Images is set when the provider's list says the model accepts images. A list that
	// reports no capabilities, such as OpenAI's, leaves it false.
	Images bool
}

type Provider interface {
	// Name is the registry id, such as "anthropic".
	Name() string
	// Stream sends one request and reports deltas to emit as they arrive. The returned
	// message is complete only when err is nil.
	Stream(ctx context.Context, req Request, emit func(Event)) (Response, error)
	Models(ctx context.Context) ([]Model, error)
}

// ErrContext means the request exceeds the model's context window.
var ErrContext = errors.New("request exceeds the model's context window")

// Args returns a call's arguments for replay: verbatim when they are a JSON object, else "{}".
// Arguments that were cut off or malformed fail every later request on servers that parse them.
func Args(s string) string {
	var obj map[string]json.RawMessage
	if json.Unmarshal([]byte(s), &obj) != nil {
		return "{}"
	}
	return s
}

// Float returns a pointer to f.
func Float(f float64) *float64 { return &f }
