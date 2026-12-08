package main

import (
	"context"
	"testing"
	"time"
)

// The allowance reads from magpie, when it runs here: the windows carry
// the percent left, and the account that serves the model is chosen.
func TestAIQuotaReadsMagpie(t *testing.T) {
	t.Skip("needs magpie at http://127.0.0.1:3425/v1")
	c := &aiClient{
		baseURL: "http://127.0.0.1:3425/v1",
		apiKey:  "magpie",
		model:   "auto/glm-5.3-flash",
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	q := c.readAIQuota(ctx)
	if q == nil {
		t.Fatal("no allowance read")
	}
	if q.err != "" {
		t.Fatalf("the allowance did not read: %s", q.err)
	}
	if q.remaining < 0 || q.remaining > 100 {
		t.Errorf("remaining %v is no percent", q.remaining)
	}
	t.Logf("%s: %v%% left", q.provider, q.remaining)
}