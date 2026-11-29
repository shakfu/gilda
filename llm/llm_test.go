package llm

import (
	"encoding/json"
	"testing"
)

func TestRequiredFromGoOrJSON(t *testing.T) {
	var decoded map[string]any
	if err := json.Unmarshal([]byte(`{"type":"object","required":["path","content"]}`), &decoded); err != nil {
		t.Fatal(err)
	}
	for _, schema := range []map[string]any{decoded, {"required": []string{"path", "content"}}} {
		if r := (ToolSpec{Schema: schema}).Required(); len(r) != 2 || r[0] != "path" || r[1] != "content" {
			t.Errorf("required %v from %T", r, schema["required"])
		}
	}
	if r := (ToolSpec{Schema: map[string]any{}}).Required(); r != nil {
		t.Errorf("no required gave %v", r)
	}
}

// A raw tab in a string, as LFM2.5 emitted, fails llama-server's parse of every later request.
func TestArgsFallsBackToAnEmptyObject(t *testing.T) {
	for in, want := range map[string]string{`{"a":1}`: `{"a":1}`, `{"a":`: `{}`, ``: `{}`, `[1]`: `{}`, "{\"a\":\"x\ty\"}": `{}`} {
		if got := Args(in); got != want {
			t.Errorf("Args(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCheckRefusesWhatNoAdapterCanSend(t *testing.T) {
	tools := []ToolSpec{{Name: "read"}}
	for name, tc := range map[string]struct {
		req Request
		ok  bool
	}{
		"plain":          {Request{Messages: []Message{{Role: User, Text: "hi"}}}, true},
		"parts":          {Request{Messages: []Message{{Role: User, Parts: []Part{{Kind: PartText, Text: "a"}, {Kind: PartImage, MediaType: "image/webp", Data: []byte("x")}, {Kind: PartDocument, MediaType: "application/pdf", Data: []byte("x")}}}}}, true},
		"empty text":     {Request{Messages: []Message{{Role: User, Parts: []Part{{Kind: PartText}}}}}, false},
		"image type":     {Request{Messages: []Message{{Role: User, Parts: []Part{{Kind: PartImage, MediaType: "image/tiff", Data: []byte("x")}}}}}, false},
		"image data":     {Request{Messages: []Message{{Role: User, Parts: []Part{{Kind: PartImage, MediaType: "image/png"}}}}}, false},
		"non-PDF":        {Request{Messages: []Message{{Role: User, Parts: []Part{{Kind: PartDocument, MediaType: "text/markdown", Data: []byte("x")}}}}}, false},
		"unknown kind":   {Request{Messages: []Message{{Role: User, Parts: []Part{{Kind: "audio", Data: []byte("x")}}}}}, false},
		"choice mode":    {Request{ToolChoice: "required"}, true},
		"choice tool":    {Request{Tools: tools, ToolChoice: "read"}, true},
		"choice unknown": {Request{Tools: tools, ToolChoice: "write"}, false},
	} {
		if err := tc.req.Check(); (err == nil) != tc.ok {
			t.Errorf("%s: err %v, want ok %v", name, err, tc.ok)
		}
	}
}
