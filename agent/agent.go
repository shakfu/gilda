// Package agent runs the tool loop: send the history, stream the reply, run the tools it asks
// for, send the results, until the model answers without a tool call.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/shakfu/gilda/llm"
	"github.com/shakfu/gilda/tool"
)

// maxCut is the default bound on resends of one round-trip whose stream ended early.
const maxCut = 2

// Declined is the result recorded for a call Approve refused.
const Declined = "the user declined this call"

// Cancelled is the result recorded for a call that a cancel stopped or skipped, so the history
// stays valid for the next prompt.
const Cancelled = "cancelled by the user"

// ErrContextFull means the last request came within 5% of the model's window, after old tool
// results were elided.
var ErrContextFull = errors.New("context window is full; start a new conversation")

var errRefused = errors.New("the model refused the request")

// ErrMaxTurns means a prompt used MaxTurns round-trips and the model still called tools.
var ErrMaxTurns = errors.New("stopped")

// ContextFull reports whether err means the conversation no longer fits, whether gilda refused
// the request or the provider did.
func ContextFull(err error) bool {
	return errors.Is(err, ErrContextFull) || errors.Is(err, llm.ErrContext)
}

type Config struct {
	Provider llm.Provider
	Model    string
	System   string
	Tools    []tool.Tool
	// MaxTokens caps one response. Default 32000; negative sends no cap, leaving the provider's
	// default, which Anthropic lacks. With no cap, Reserve is asked for no output tokens.
	MaxTokens int64
	Effort    string
	// Temperature, TopP and Stop go into every request; see llm.Request. An adapter whose API
	// lacks one refuses the request rather than drop it.
	Temperature *float64
	TopP        *float64
	Stop        []string
	// MaxTurns caps provider round-trips per prompt. Default 64.
	MaxTurns int
	// StreamRetries bounds the resends of a round-trip whose stream ended early. Each resend
	// sends the whole request again. Default 2; negative means none.
	StreamRetries int
	// OutputCap bounds one tool result in bytes. Default tool.OutputCap.
	OutputCap int
	// Context is the model's window in tokens; 0 when unknown, which turns off elision and the
	// full-window check.
	Context int64
	// Images is set when the model accepts images. Otherwise images that tools returned stay in
	// the history, for a later model that does, but each request carries a note in their place.
	Images bool
	// KeepResults is how many recent tool messages keep their results whole when the window
	// passes 70% and older results are elided. Default 4; negative turns elision off.
	KeepResults int
	// Prices estimates cost for providers that report none. May be nil; *price.Catalog
	// implements it.
	Prices Pricer
	// SessionID keys prompt caching.
	SessionID string
	// Reserve, when set, is asked before each request with an estimate of its input tokens and
	// its output cap. It returns the output cap to send instead, and settle, which the request
	// calls with its usage, or with nil when it did not complete. A task budget uses it.
	Reserve func(ctx context.Context, input, output int64) (grant int64, settle func(*llm.Usage), err error)
	// Approve, when set, is asked before each call runs; label is what Label reports, such as
	// "$ go test". A refusal goes back to the model as Declined, an error as its text. Nil runs
	// every call; permission.Approver builds one from a mode.
	Approve func(ctx context.Context, t tool.Tool, call llm.ToolCall, label string) (bool, error)
}

type Agent struct {
	Config
	History []llm.Message
	// Usage totals the session, across /clear.
	Usage llm.Usage
	// Used is the context the last request filled: its prompt plus its output. After an
	// elision it is an estimate until the next response.
	Used int64
	// warned is set once the model has been told the window is nearly full.
	warned bool
	// seq tells this agent's generated call ids from a subagent's; 0 until first needed.
	seq int64
	// Tasks holds the background tasks this agent started; nil when it cannot start any.
	Tasks *Tasks
}

// agents numbers the agents that generate call ids.
var agents atomic.Int64

func New(cfg Config) *Agent {
	if cfg.MaxTokens == 0 {
		cfg.MaxTokens = 32000
	}
	if cfg.MaxTurns == 0 {
		cfg.MaxTurns = 64
	}
	switch {
	case cfg.StreamRetries == 0:
		cfg.StreamRetries = maxCut
	case cfg.StreamRetries < 0:
		cfg.StreamRetries = 0
	}
	if cfg.OutputCap == 0 {
		cfg.OutputCap = tool.OutputCap
	}
	return &Agent{Config: cfg}
}

// Event is one of the types below, reported as a run progresses.
type Event interface{ event() }

type (
	Text      struct{ Text string }
	Reasoning struct{ Text string }
	// ToolStart fires when the model opens a call, before its arguments arrive.
	ToolStart struct{ Name string }
	ToolCall  struct {
		Call  llm.ToolCall
		Label string
	}
	ToolResult struct {
		Call   llm.ToolCall
		Label  string
		Result tool.Result
		// Err is set when the tool failed; its text is what the model received.
		Err error
	}
	// Retry reports that the provider's SDK is sending a request again: Attempt counts from 1,
	// and Reason is why the previous attempt failed, such as "429 Too Many Requests".
	Retry struct {
		Attempt int
		Reason  string
	}
	// Elided reports that Results old tool results, Bytes in all, were replaced by stubs to
	// free context.
	Elided struct {
		Results, Bytes int
	}
	// TaskDone reports a finished subagent. Its usage is in the session's once: a frontend
	// counts it from a TaskDone that is not inside a TaskEvent.
	TaskDone struct {
		ID, Name   string
		Background bool
		Usage      llm.Usage
		Turns      int
		// Err is why the subagent stopped, if it failed or was cancelled.
		Err error
	}
	// TaskEvent is an event from inside a task: its tool calls and results, its retries, and
	// its own tasks finishing. ID is the task the event is from, at any depth, so TaskEvents
	// never nest; a nested task's TaskDone arrives in its parent's TaskEvent.
	TaskEvent struct {
		ID, Name string
		Event    Event
	}
	// Response closes one provider round-trip.
	Response struct {
		Text  string
		Usage llm.Usage
		Stop  llm.StopReason
	}
)

func (Text) event()       {}
func (Reasoning) event()  {}
func (ToolStart) event()  {}
func (ToolCall) event()   {}
func (ToolResult) event() {}
func (Response) event()   {}
func (Retry) event()      {}
func (Elided) event()     {}
func (TaskDone) event()   {}
func (TaskEvent) event()  {}

// Pricer estimates the cost of usage on a provider's model; ok is false when it has no rates.
// Tasks copy their parent's Pricer and call it from their own goroutines, so it must be safe
// for concurrent use. Store nil, not a nil pointer, for no prices: the nil check sees only nil.
type Pricer interface {
	Cost(provider, model string, u llm.Usage) (cost float64, ok bool)
}

// Result summarises one prompt.
type Result struct {
	Text  string
	Turns int
	Usage llm.Usage
	// Stop is the last response's stop reason. StopMaxTokens with a nil error means Text was
	// cut off at the output limit.
	Stop llm.StopReason
}

// Reset starts a new conversation. Session usage is kept.
func (a *Agent) Reset() {
	a.History = nil
	a.Used = 0
	a.warned = false
}

// Run sends prompt and loops until the model stops calling tools. On a failure before the model
// replied, the prompt is taken back out of the history.
func (a *Agent) Run(ctx context.Context, prompt string, emit func(Event)) (Result, error) {
	return a.RunMessage(ctx, llm.Message{Role: llm.User, Text: prompt}, emit)
}

// RunMessage is Run for a user message that may carry Parts, such as attached images.
func (a *Agent) RunMessage(ctx context.Context, msg llm.Message, emit func(Event)) (Result, error) {
	if msg.Role != llm.User {
		return Result{}, fmt.Errorf("agent: a prompt must be a user message, not %q", msg.Role)
	}
	if emit == nil {
		emit = func(Event) {}
	}
	start := len(a.History)
	a.History = append(a.History, msg)
	var res Result
	cut := 0 // consecutive round-trips whose stream ended early
	for res.Turns < a.MaxTurns {
		if a.manageContext(emit) {
			// Completed turns stay: their tools already changed files the model must remember.
			if len(a.History) == start+1 {
				a.History = a.History[:start]
			}
			return res, ErrContextFull
		}
		rctx := llm.WithRetries(ctx, func(attempt int, reason string) {
			emit(Retry{Attempt: attempt, Reason: reason})
		})
		req := a.request()
		var settle func(*llm.Usage)
		if a.Reserve != nil {
			grant, s, err := a.Reserve(ctx, a.inputEstimate(req), req.MaxTokens)
			if err != nil {
				if len(a.History) == start+1 {
					a.History = a.History[:start]
				}
				return res, err
			}
			req.MaxTokens, settle = grant, s
		}
		resp, err := a.Provider.Stream(rctx, req, func(e llm.Event) {
			switch e.Kind {
			case llm.TextDelta:
				emit(Text{e.Text})
			case llm.ReasoningDelta:
				emit(Reasoning{e.Text})
			case llm.ToolStart:
				emit(ToolStart{e.Text})
			}
		})
		if settle != nil {
			if err != nil {
				settle(nil)
			} else {
				settle(&resp.Usage)
			}
		}
		// A stream that ended early left no trace in the history, so the same request can go
		// again. The SDKs retry failed requests but not a response cut off mid-stream.
		if errors.Is(err, llm.ErrIncomplete) && ctx.Err() == nil && cut < a.StreamRetries {
			cut++
			emit(Retry{Attempt: cut, Reason: err.Error()})
			continue
		}
		if err != nil {
			if len(a.History) == start+1 {
				a.History = a.History[:start]
			}
			return res, err
		}
		cut = 0
		res.Turns++
		a.price(&resp.Usage)
		a.Usage.Add(resp.Usage)
		res.Usage.Add(resp.Usage)
		a.Used = resp.Usage.Input + resp.Usage.Output

		msg := resp.Message
		if msg.Text == "" && len(msg.Calls) == 0 {
			// Anthropic rejects an assistant message with no content, and a reasoning-only
			// Responses item needs a following item, so an empty reply would break every later
			// request.
			msg.Text, msg.Native = "(no response)", nil
		}
		for i := range msg.Calls {
			// Some local servers send calls without ids; results must still address them. The
			// history length keeps ids unique across a resumed session.
			if msg.Calls[i].ID == "" {
				if a.seq == 0 {
					a.seq = agents.Add(1)
				}
				msg.Calls[i].ID = fmt.Sprintf("call_%d_%d_%d", a.seq, len(a.History), i)
			}
		}
		a.History = append(a.History, msg)
		res.Text, res.Stop = resp.Message.Text, resp.Stop
		emit(Response{Text: resp.Message.Text, Usage: resp.Usage, Stop: resp.Stop})

		// Calls in a cut-off or refused response are answered with this error instead of run.
		var skip error
		switch resp.Stop {
		case llm.StopMaxTokens:
			skip = errors.New("response was cut off at the output limit; retry with a smaller call")
		case llm.StopRefusal:
			skip = errRefused
		}
		if len(msg.Calls) > 0 {
			tctx := context.WithValue(ctx, runKey{}, &runState{agent: a, res: &res, emit: emit})
			results, err := a.runTools(tctx, msg.Calls, skip, emit)
			// A task that finished meanwhile is named after the last result, so the model hears of
			// it without a message of its own.
			if n := a.Tasks.Notice(); n != "" && len(results) > 0 {
				results[len(results)-1].Content += "\n\n" + n
			}
			a.History = append(a.History, llm.Message{Role: llm.Tool, Results: results})
			if err != nil {
				return res, err
			}
		}
		switch {
		case resp.Stop == llm.StopRefusal:
			return res, errRefused
		case len(msg.Calls) == 0:
			return res, nil
		}
	}
	return res, fmt.Errorf("%w after %d round-trips; raise --max-turns or continue with a new prompt", ErrMaxTurns, a.MaxTurns)
}

func (a *Agent) request() llm.Request {
	return llm.Request{
		Model:       a.Model,
		System:      a.System,
		Messages:    a.messages(),
		Tools:       tool.Specs(a.Tools),
		MaxTokens:   max(a.MaxTokens, 0),
		Effort:      a.Effort,
		Temperature: a.Temperature,
		TopP:        a.TopP,
		Stop:        a.Stop,
		SessionID:   a.SessionID,
	}
}

// inputEstimate is what a request's prompt may cost in tokens: its text at bytesPerToken, or the
// last request's prompt and output, whichever is more.
func (a *Agent) inputEstimate(req llm.Request) int64 {
	n := len(req.System)
	for _, m := range req.Messages {
		n += len(m.Text)
		for _, p := range m.Parts {
			// A document is counted at its encoded size, which overstates a PDF's tokens.
			if p.Kind == llm.PartImage {
				n += imageTokens * bytesPerToken
			} else {
				n += len(p.Text) + len(p.Data)
			}
		}
		for _, c := range m.Calls {
			n += len(c.Name) + len(c.Arguments)
		}
		for _, r := range m.Results {
			n += len(r.Content) + len(r.Images)*imageTokens*bytesPerToken
		}
	}
	if specs, err := json.Marshal(req.Tools); err == nil {
		n += len(specs)
	}
	return max(int64(n/bytesPerToken), a.Used)
}

// imageNote replaces images for a model that does not accept them.
const imageNote = "\n[gilda: the image was not sent, since this model does not accept images]"

// messages is the history as the model receives it: without images unless it accepts them.
func (a *Agent) messages() []llm.Message {
	if a.Images {
		return a.History
	}
	var out []llm.Message
	for i, m := range a.History {
		if !hasImages(m) {
			continue
		}
		if out == nil {
			out = slices.Clone(a.History)
		}
		rs := slices.Clone(m.Results)
		for j := range rs {
			if len(rs[j].Images) > 0 {
				rs[j].Images, rs[j].Content = nil, rs[j].Content+imageNote
			}
		}
		out[i].Results = rs
		if hasImagePart(m) {
			ps := make([]llm.Part, 0, len(m.Parts))
			for _, p := range m.Parts {
				if p.Kind == llm.PartImage {
					p = llm.Part{Kind: llm.PartText, Text: strings.TrimPrefix(imageNote, "\n")}
				}
				ps = append(ps, p)
			}
			out[i].Parts = ps
		}
	}
	if out == nil {
		return a.History
	}
	return out
}

func hasImages(m llm.Message) bool {
	for _, r := range m.Results {
		if len(r.Images) > 0 {
			return true
		}
	}
	return hasImagePart(m)
}

func hasImagePart(m llm.Message) bool {
	for _, p := range m.Parts {
		if p.Kind == llm.PartImage {
			return true
		}
	}
	return false
}

// runTools runs calls in order. Every call gets a result, even after a cancel, because the next
// request must answer each one.
func (a *Agent) runTools(ctx context.Context, calls []llm.ToolCall, skip error, emit func(Event)) ([]llm.ToolResult, error) {
	results := make([]llm.ToolResult, 0, len(calls))
	for _, c := range calls {
		if ctx.Err() != nil {
			results = append(results, llm.ToolResult{CallID: c.ID, Content: Cancelled, IsError: true})
			continue
		}
		t := tool.Find(a.Tools, c.Name)
		args := json.RawMessage(c.Arguments)
		var label string
		if t != nil {
			label = t.Label(args)
		} else {
			label = c.Name
		}
		emit(ToolCall{Call: c, Label: label})

		var out tool.Result
		var err error
		switch {
		case skip != nil:
			err = skip
		case t == nil:
			err = fmt.Errorf("unknown tool %q", c.Name)
		default:
			out, err = a.run(ctx, t, c, label, args)
		}
		if err != nil && ctx.Err() != nil {
			err = errors.New(Cancelled)
		}
		emit(ToolResult{Call: c, Label: label, Result: out, Err: err})
		if err != nil {
			results = append(results, llm.ToolResult{CallID: c.ID, Content: err.Error(), IsError: true})
		} else {
			results = append(results, llm.ToolResult{CallID: c.ID, Content: tool.Cap(out.Output, a.OutputCap), Images: out.Images})
		}
	}
	return results, ctx.Err()
}

// run binds the call when the tool is a tool.Binder, asks Approve, when set, then runs it.
func (a *Agent) run(ctx context.Context, t tool.Tool, c llm.ToolCall, label string, args json.RawMessage) (tool.Result, error) {
	var bindErr error
	if b, ok := t.(tool.Binder); ok {
		if bound, err := b.Bind(args); err != nil {
			bindErr = err
		} else {
			t = bound
		}
	}
	if a.Approve != nil {
		ok, err := a.Approve(ctx, t, c, label)
		switch {
		case err != nil:
			return tool.Result{}, err
		case !ok:
			return tool.Result{}, errors.New(Declined)
		}
	}
	if bindErr != nil {
		return tool.Result{}, bindErr
	}
	return t.Run(ctx, args)
}

// price fills in an estimated cost when the provider reported none.
func (a *Agent) price(u *llm.Usage) {
	if u.Cost != nil {
		return
	}
	if a.Prices == nil {
		return
	}
	if c, ok := a.Prices.Cost(a.Provider.Name(), a.Model, *u); ok {
		u.Cost, u.Estimated = &c, true
	}
}
