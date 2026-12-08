package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// aiQuotaRefresh is how long a reading of what is left stands, so that the
// sidebar asks once rather than on every frame.
const aiQuotaRefresh = 60 * time.Second

// aiQuota is what is left of the account the answers are asked from, as
// magpie tells it.
type aiQuota struct {
	// provider is whose allowance this is, as "grok".
	provider string
	// remaining is what is left, 0 to 100.
	remaining float64
	// resetsAt is when it starts again, the zero time when unknown.
	resetsAt time.Time
	// err is why it could not be read, "" for none.
	err string
}

// aiQuotaWindow is one usage window of an account, as magpie's
// /v1/magpie/quotas tells it: Remaining is a percent, and Used no reading
// at all when Text is set, which says the window is its display alone.
type aiQuotaWindow struct {
	Name      string  `json:"name"`
	Used      float64 `json:"used"`
	Remaining float64 `json:"remaining"`
	ResetsAt  string  `json:"resetsAt"`
	Unlimited bool    `json:"unlimited"`
	// Text says the window is the display alone, as credits held or a gift
	// to claim; its Used is no reading then.
	Text  bool    `json:"text"`
	Display string `json:"display"`
	Amount  float64 `json:"amount"`
	Limit   float64 `json:"limit"`
	Unit    string  `json:"unit"`
	// Balance is what is left of a wallet that counts no total.
	Balance  float64 `json:"balance"`
	HoldsWhy string  `json:"holdsWhy"`
	Aside    bool    `json:"aside"`
}

// aiQuotaAccount is one account, coding plan or key magpie counts.
type aiQuotaAccount struct {
	Provider string          `json:"provider"`
	Name     string          `json:"name"`
	Kind     string          `json:"kind"`
	Windows  []aiQuotaWindow `json:"windows"`
	Error    string          `json:"error"`
	ReadAt   string          `json:"readAt"`
}

// aiQuotaResponse is what /v1/magpie/quotas answers.
type aiQuotaResponse struct {
	Object string            `json:"object"`
	Data   []aiQuotaAccount  `json:"data"`
}

// readAIQuota tells what is left of the allowance behind the model the
// sidebar asks, "" when none is known.
func (c *aiClient) readAIQuota(ctx context.Context) *aiQuota {
	if c.baseURL == "" {
		return nil
	}
	// The quotas live at the gateway's root, which baseURL ends at /v1 of.
	root := strings.TrimSuffix(c.baseURL, "/v1")
	// kept=1 gives the last readings, so that a sidebar that shows the
	// number on each frame asks the vendors once.
	u := root + "/v1/magpie/quotas?kept=1"
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return &aiQuota{err: err.Error()}
	}
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	hc := http.Client{Timeout: 10 * time.Second}
	resp, err := hc.Do(req)
	if err != nil {
		return &aiQuota{err: err.Error()}
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return &aiQuota{err: fmt.Sprintf("reading the allowance ended with %d", resp.StatusCode)}
	}
	var out aiQuotaResponse
	if json.NewDecoder(resp.Body).Decode(&out) != nil {
		return &aiQuota{err: "the allowance did not read"}
	}
return pickAIQuota(out.Data, c.modelProvider(ctx, root))
}

// modelProvider tells whose the model is, as "autoclaw-cn" of
// "auto/glm-5.3-flash", from the gateway's models, "" when it is not there.
func (c *aiClient) modelProvider(ctx context.Context, root string) string {
	req, err := http.NewRequestWithContext(ctx, "GET", root+"/v1/models", nil)
	if err != nil {
		return ""
	}
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	hc := http.Client{Timeout: 10 * time.Second}
	resp, err := hc.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return ""
	}
	var out struct {
		Data []struct {
			ID      string `json:"id"`
			OwnedBy string `json:"owned_by"`
		} `json:"data"`
	}
	if json.NewDecoder(resp.Body).Decode(&out) != nil {
		return ""
	}
	for _, m := range out.Data {
		if m.ID == c.model {
			return m.OwnedBy
		}
	}
	return ""
}

// pickAIQuota chooses the account whose models the asked one spends, from
// the ones magpie counts. A model "auto/glm-5.3-flash" goes to the account
// that serves "glm…", and a group to its members'.
// pickAIQuota chooses the account whose models the asked one spends, from
// the ones magpie counts. provider is whose the model is read to be, as
// "autoclaw-cn", and falls back to the tightest account when none is named.
func pickAIQuota(accounts []aiQuotaAccount, provider string) *aiQuota {
	if len(accounts) == 0 {
		return nil
	}
	least := func(a, b *aiQuota) *aiQuota {
		switch {
		case b == nil:
			return a
		case a == nil:
			return b
		case b.remaining < a.remaining:
			return b
		}
		return a
	}
	var named, usable *aiQuota
	for _, acc := range accounts {
		if acc.Error != "" {
			continue
		}
		q := quotaOf(acc)
		if q == nil {
			continue
		}
		usable = least(usable, q)
		if provider != "" && strings.EqualFold(acc.Provider, provider) {
			named = least(named, q)
		}
	}
	if named != nil {
		return named
	}
	return usable
}

// quotaOf is the tightest window of an account that counts, nil when none
// of its windows is a reading.
func quotaOf(acc aiQuotaAccount) *aiQuota {
	var tight, aside *aiQuota
	for _, w := range acc.Windows {
		// A window with no limit has nothing to run out of.
		if w.Unlimited {
			continue
		}
		remaining, ok := w.percent()
		if !ok {
			continue
		}
		q := &aiQuota{provider: acc.Name, remaining: remaining}
		if q.provider == "" {
			q.provider = acc.Provider
		}
		if w.ResetsAt != "" {
			if t, err := time.Parse(time.RFC3339, w.ResetsAt); err == nil {
				q.resetsAt = t
			}
		}
		// A window aside repeats one counted already, so it is the reading
		// only when the account has none of its own, as a plan that counts
		// its credits in one aside window.
		if w.Aside {
			if aside == nil || q.remaining < aside.remaining {
				aside = q
			}
			continue
		}
		if tight == nil || q.remaining < tight.remaining {
			tight = q
		}
	}
	if tight != nil {
		return tight
	}
	return aside
}

// percent is what is left of a window, 0 to 100, and whether it is a
// reading: a window that counts its own amount and limit, as credits, gives
// the share of them left; one that is its display alone, as a gift to
// claim, gives none.
func (w aiQuotaWindow) percent() (float64, bool) {
	// A wallet that counts a total reads by its amount and limit, which
	// the vendor keeps, rather than the percent it repeats.
	if w.Limit > 0 {
		left := w.Limit - w.Amount
		if left < 0 {
			left = 0
		}
		return left / w.Limit * 100, true
	}
	// A window that is its display alone, or a wallet with no total, has
	// no percent of its own.
	if w.Text || w.Balance > 0 {
		return 0, false
	}
	return w.Remaining, true
}
