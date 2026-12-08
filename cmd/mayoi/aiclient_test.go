package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// The turns go to the endpoint as an OpenAI-compatible one reads them:
// "role" and "content" in lowercase, and no reasoning of their own.
func TestAIChatMessageMarshals(t *testing.T) {
	raw, err := json.Marshal([]aiChatMessage{
		{Role: "user", Content: "hi", Thinking: "why"},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := string(raw)
	if strings.Contains(got, `"Role"`) || strings.Contains(got, `"Content"`) {
		t.Fatalf("the turns marshal their fields as %s", got)
	}
	if !strings.Contains(got, `"role":"user"`) || !strings.Contains(got, `"content":"hi"`) {
		t.Fatalf("the turns marshal as %s", got)
	}
	if strings.Contains(got, "why") {
		t.Errorf("the reasoning goes to the endpoint: %s", got)
	}
}

// magpie, when it runs here, answers the sidebar's client: the pieces come
// in, the reasoning first and then the answer.
func TestAIClientStreamsMagpie(t *testing.T) {
	t.Skip("needs magpie at http://127.0.0.1:3425/v1")
	c := &aiClient{
		baseURL: "http://127.0.0.1:3425/v1",
		apiKey:  "magpie",
		model:   "auto/glm-5.3-flash",
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var reasoning, answer strings.Builder
	var tokens int
	text, calls, err := c.StreamChat(ctx, []aiChatMessage{
		{Role: "user", Content: "Reply with exactly: OK"},
	}, nil, func(s string) { reasoning.WriteString(s) }, func(s string) { answer.WriteString(s) }, &tokens)
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	if len(calls) != 0 {
		t.Errorf("asked for tools: %v", calls)
	}
	if answer.String() == "" {
		t.Fatalf("no answer came, text %q", text)
	}
	if text != answer.String() {
		t.Errorf("text %q, the answer %q", text, answer.String())
	}
	t.Logf("reasoning %d bytes, answer %q", reasoning.Len(), answer.String())
}