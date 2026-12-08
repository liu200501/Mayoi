package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// aiChatMessage is a turn of the conversation the Ask AI sidebar holds:
// Role is "user" or "assistant", and Content what it said.
type aiChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
	// Thinking is the reasoning a gateway streamed apart from the answer,
	// which is shown while it comes and kept out of what goes back to the
	// model.
	Thinking string `json:"-"`
	// ToolCalls are the tools the model asked for in this turn, and
	// ToolCallID names the call a "tool" turn answers.
	ToolCalls  []aiToolCall `json:"tool_calls,omitempty"`
	ToolCallID string       `json:"tool_call_id,omitempty"`
}

// aiClient asks an OpenAI-compatible endpoint, as a gateway's, which keeps
// the answers coming in pieces.
type aiClient struct {
	baseURL string
	apiKey  string
	model   string
	// temperature is how much the answers vary, 0 for the model's own.
	temperature float64
	// http is the client the requests go by, nil for a plain one.
	http *http.Client
}

// newAIClient makes the client the settings name.
func (a *app) newAIClient() *aiClient {
	p := a.prefs()
	base := strings.TrimSpace(p.AIBaseURL)
	if base == "" {
		// Mayoi's own gateway, unless one is set: the one an account signed
		// in reaches, which the Ask AI sidebar leaves to the commit
		// message's client.
		base = monURL() + "/api/v1/ai/v1"
	}
	return &aiClient{
		baseURL:     strings.TrimRight(base, "/"),
		apiKey:      strings.TrimSpace(p.AIAPIKey),
		model:       strings.TrimSpace(p.AIModel),
		temperature: p.AITemperature,
	}
}

// aiChatRequest is what an OpenAI-compatible endpoint takes for an answer:
// the model, the turns so far, and whether it comes in pieces.
type aiChatRequest struct {
	Model       string          `json:"model"`
	Messages    []aiChatMessage `json:"messages"`
	Stream      bool            `json:"stream"`
	Temperature float64         `json:"temperature,omitempty"`
	Tools       []aiToolDef     `json:"tools,omitempty"`
}

// aiChatChunk is a piece of an answer, as an OpenAI-compatible endpoint
// sends it: the first choice's delta holds the text that came, and the
// reasoning a gateway streams apart from it, as magpie does.
type aiChatChunk struct {
	Choices []struct {
		Delta struct {
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"`
			// ToolCalls come in pieces too, each naming its place among
			// the calls of the turn, whose name and arguments grow.
			ToolCalls []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	// Usage, when the gateway sends it, tells what the turn took.
	Usage *struct {
		TotalTokens int `json:"total_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
	} `json:"error"`
}

// aiRefused is an answer the endpoint refused, with the status it came with.
type aiRefused struct {
	status      int
	code, cause string
}

func (e *aiRefused) Error() string {
	if e.cause != "" {
		return fmt.Sprintf("ai: %s (%d)", e.cause, e.status)
	}
	return fmt.Sprintf("ai: the endpoint refused the request (%d)", e.status)
}

// StreamChat sends the turns to the model and calls onText, if not nil,
// with each piece of the answer as it arrives. A gateway that streams its
// reasoning apart from the answer, as magpie does, gives it to onReasoning
// when that is not nil, and keeps it out of the answer. When the model asks
// for tools, and tools are not nil, it returns what it asked for and no
// tool ran here: the caller does them and asks again with the results.
// It returns the whole answer, what the turn took in tokens, the calls the
// model asked for, and why it ended short, if it did.
func (c *aiClient) StreamChat(ctx context.Context, msgs []aiChatMessage, tools []aiToolDef, onReasoning, onText func(string), tokens *int) (string, []aiToolCall, error) {
	if c.model == "" {
		return "", nil, errors.New("ai: no model set, name one in the settings")
	}
	body, err := json.Marshal(aiChatRequest{
		Model: c.model, Messages: msgs, Stream: true, Temperature: c.temperature, Tools: tools,
	})
	if err != nil {
		return "", nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", c.baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	// An answer takes longer than a plain request's timeout: ctx bounds it.
	hc := http.Client{}
	if c.http != nil {
		hc = *c.http
	}
	hc.Timeout = 0
	resp, err := hc.Do(req)
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		e := &aiRefused{status: resp.StatusCode}
		var refused struct {
			Error struct {
				Message string `json:"message"`
				Type    string `json:"type"`
			} `json:"error"`
		}
		if json.Unmarshal(raw, &refused) == nil {
			e.code, e.cause = refused.Error.Type, refused.Error.Message
		}
		return "", nil, e
	}

	var text strings.Builder
	// Calls by their place in the turn, whose name and arguments grow as
	// their pieces come, and whose id comes once.
	var calls []aiToolCall
	var args []strings.Builder
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		data, ok := strings.CutPrefix(sc.Text(), "data:")
		if !ok {
			continue
		}
		data = strings.TrimSpace(data)
		if data == "[DONE]" {
			break
		}
		var chunk aiChatChunk
		if json.Unmarshal([]byte(data), &chunk) != nil {
			continue
		}
		if chunk.Error != nil {
			return text.String(), nil, &aiRefused{status: http.StatusOK, code: chunk.Error.Type, cause: chunk.Error.Message}
		}
		if chunk.Usage != nil && tokens != nil && chunk.Usage.TotalTokens > 0 {
			*tokens = chunk.Usage.TotalTokens
		}
		for _, ch := range chunk.Choices {
			if ch.Delta.ReasoningContent != "" && onReasoning != nil {
				onReasoning(ch.Delta.ReasoningContent)
			}
			if ch.Delta.Content != "" {
				text.WriteString(ch.Delta.Content)
				if onText != nil {
					onText(ch.Delta.Content)
				}
			}
			for _, tc := range ch.Delta.ToolCalls {
				// A call names its place in the turn: the pieces of one call
				// come together under that place.
				for len(calls) <= tc.Index {
					calls = append(calls, aiToolCall{Type: "function"})
					args = append(args, strings.Builder{})
				}
				if tc.ID != "" {
					calls[tc.Index].ID = tc.ID
				}
				if tc.Function.Name != "" {
					calls[tc.Index].Function.Name += tc.Function.Name
				}
				if tc.Function.Arguments != "" {
					args[tc.Index].WriteString(tc.Function.Arguments)
				}
			}
		}
	}
	if err := sc.Err(); err != nil {
		return text.String(), nil, err
	}
	for i := range calls {
		calls[i].Function.Arguments = args[i].String()
	}
	return text.String(), calls, nil
}