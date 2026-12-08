package main

import (
	"cmp"
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"mayoi/locales"
)

// aiAnswerTimeout is how long the Ask AI sidebar lets an answer take.
const aiAnswerTimeout = 5 * time.Minute

// aiChat is the conversation the Ask AI sidebar holds, and the answer
// coming into it, if any.
type aiChat struct {
	// msgs are the turns so far, oldest first: what the person asked and
	// what the model answered.
	msgs []aiChatMessage
	// input is the box the next question is typed in.
	input string
	// writing is the answer coming in, nil while none is.
	writing *aiWriting2
	// scroll is where the conversation shows.
	scroll ui.ScrollState
	// err is why the last answer ended short, "" for none.
	err string
	// tokens is what the last answer took, 0 until one came.
	tokens int
	// quota is what is left of the allowance, nil until read.
	quota *aiQuota
	// quotaAt is when the quota was last read.
	quotaAt time.Time
}

// aiWriting2 is an answer the sidebar is taking in: cancel stops it, and
// started is set once its first piece came.
type aiWriting2 struct {
	cancel  context.CancelFunc
	started bool
}

// askAI asks the model what the person picked in the editor, opening the
// sidebar on the conversation.
func (a *app) ensureAI() *aiChat {
	if a.ai == nil {
		a.ai = &aiChat{}
	}
	return a.ai
}

// askAI asks the model what the person picked in the editor, opening the
// sidebar on the conversation.
func (a *app) askAI(d *editor, text string) {
	ch := a.ensureAI()
	ch.err = ""
	// What was picked, or the whole line when nothing is, and where from.
	prompt := text
	if strings.TrimSpace(prompt) == "" {
		prompt = "Explain this file."
	}
	name := d.name()
	if name != "" {
		prompt = "From " + name + ":\n\n```\n" + prompt + "\n```\n\nExplain this."
	}
	a.window.SidebarClosed, a.window.SidebarView = false, "ai"
	ch.msgs = append(ch.msgs, aiChatMessage{Role: "user", Content: prompt})
	a.refreshAIQuota()
	a.askAIFor(ch)
	a.invalidate()
}

// aiToolRounds is how many times the model may ask for tools before the
// sidebar stops it, so that a model that keeps asking ends.
const aiToolRounds = 12

// askAIFor has the model answer the conversation so far, into the sidebar
// as it comes. It does what the model asks of the workspace, with the
// answer which asks again until the model stops asking.
func (a *app) askAIFor(ch *aiChat) {
	if ch.writing != nil {
		a.stopAIBecause(ch)
	}
	client := a.newAIClient()
	w := &aiWriting2{}
	ctx, cancel := context.WithTimeout(context.Background(), aiAnswerTimeout)
	w.cancel = cancel
	ch.writing = w
	// The answer is the last turn, filled as the pieces come.
	ch.msgs = append(ch.msgs, aiChatMessage{Role: "assistant"})
	a.aiRound(ch, w, ctx, cancel, client, 0, 0)
}

// aiRound asks the model once with the conversation so far, and does what
// it asks of the workspace: each tool runs, and the answer which follows
// asks again, until the model stops asking or the rounds run out. It runs
// on the frame that shows the sidebar, so that the turns it appends are the
// ones it shows.
func (a *app) aiRound(ch *aiChat, w *aiWriting2, ctx context.Context, cancel context.CancelFunc, client *aiClient, round, total int) {
	if ch.writing != w {
		return
	}
	if round >= aiToolRounds || ctx.Err() != nil {
		a.finishAI(ch, w, cancel, total, nil)
		return
	}
	at := len(ch.msgs) - 1
	turns := append([]aiChatMessage(nil), ch.msgs[:at]...)
	turns = append(turns, aiChatMessage{Role: "assistant", Content: ch.msgs[at].Content})
	go func() {
		var tokens int
		var calls []aiToolCall
		_, calls, err := client.StreamChat(ctx, turns, aiTools(), func(s string) {
			a.post(func() {
				if ch.writing != w {
					return
				}
				w.started = true
				ch.msgs[at].Thinking += s
			})
		}, func(s string) {
			a.post(func() {
				if ch.writing != w {
					return
				}
				w.started = true
				ch.msgs[at].Content += s
			})
		}, &tokens)
		a.post(func() {
			if ch.writing != w {
				return
			}
			if err != nil {
				a.finishAI(ch, w, cancel, total+tokens, err)
				return
			}
			if len(calls) == 0 {
				a.finishAI(ch, w, cancel, total+tokens, nil)
				return
			}
			// The model asked for tools: each runs apart from the frame, which may
			// wait for the person to allow it, and its result goes back as the
			// turn that answers it.
			go func() {
				var results []aiChatMessage
				for _, call := range calls {
					res := a.runAITool(call)
					results = append(results, aiChatMessage{Role: "tool", Content: res.text, ToolCallID: call.ID})
				}
				a.post(func() {
					if ch.writing != w {
						return
					}
					ch.msgs = append(ch.msgs, results...)
					// The answer which follows the tools asks again.
					ch.msgs = append(ch.msgs, aiChatMessage{Role: "assistant"})
					w.started = false
					a.invalidate()
					a.aiRound(ch, w, ctx, cancel, client, round+1, total+tokens)
				})
			}()
		})
	}()
}

// finishAI ends an answer: it keeps what it said, says why it ended short
// when it did, and tells what is left of the allowance.
func (a *app) finishAI(ch *aiChat, w *aiWriting2, cancel context.CancelFunc, tokens int, err error) {
	if ch.writing != w {
		return
	}
	cancel()
	ch.writing = nil
	ch.tokens = tokens
	// An answer that said nothing leaves no turn behind.
	if last := len(ch.msgs) - 1; last >= 0 && ch.msgs[last].Content == "" && ch.msgs[last].Role == "assistant" {
		ch.msgs = ch.msgs[:last]
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		ch.err = aiErrorText(err)
	}
	ch.quotaAt = time.Time{}
	a.refreshAIQuota()
	a.invalidate()
}

// stopAIBecause stops the answer coming in, which keeps what it said.
func (a *app) stopAIBecause(ch *aiChat) {
	if w := ch.writing; w != nil {
		ch.writing = nil
		w.cancel()
	}
}

// aiErrorText says why an answer ended short, in the words of its cause.
func aiErrorText(err error) string {
	var refused *aiRefused
	if errors.As(err, &refused) {
		return refused.Error()
	}
	return err.Error()
}

// showAI shows the Ask AI conversation in the sidebar.
func (a *app) showAI() {
	a.window.SidebarClosed, a.window.SidebarView = false, "ai"
	a.settings.Changed()
	a.refreshAIQuota()
}

// aiInputLines is how many lines the question box grows to, six unless the
// settings name another.
func (a *app) aiInputLines() int {
	if n := a.prefs().AIInputLines; n > 0 {
		return n
	}
	return 6
}

// aiSidebar shows the conversation, with the question's box under it.
func (a *app) aiSidebar(c *ui.Context) {
	p := a.pal
	ch := a.ensureAI()
	ui.Column(c.Key("ai-body")).Grow(1).MinHeight(0).Shrink(1).Children(func() {
		if len(ch.msgs) == 0 && ch.err == "" {
			ui.Column(c).Grow(1).MinHeight(0).Padding(0, 8).Gap(6).Justify(ui.Center).Children(func() {
				ui.Text(c, "Select code in the editor and ask the AI about it.").FontSize(12.5).TextColor(p.muted)
			})
			return
		}
		ui.Scroll(c.Key("ai-scroll")).Grow(1).MinHeight(0).TrackScroll(&ch.scroll).Children(func() {
			for _, m := range ch.msgs {
				aiTurn(c, a, m)
			}
			if ch.err != "" {
				ui.Text(c, ch.err).FontSize(12).TextColor(p.dangerFg).ClipX()
			}
		})
	})
	// The question's box, and the button that stops the answer, if any.
	if w := ch.writing; w != nil {
		ui.Row(c).Height(38).Padding(0, 8, 0, 8).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "Answering…").FontSize(12).TextColor(p.faint).SingleLine().Grow(1)
			if ui.Button(c, locales.AiStop()).Clicked() {
				a.stopAIBecause(ch)
			}
		})
	} else {
		// The question's box grows with what it holds, up to six lines, and
		// goes back to one when it is sent: Enter breaks the line, and
		// Cmd+Enter sends it.
		ui.Column(c).Gap(4).Margin(0, 8, 0, 8).Shrink(0).FillWidth().Children(func() {
			in := ui.TextArea(c.Key("ai-ask"), &ch.input).FontSize(12.5).Lines(1, a.aiInputLines()).Padding(8, 10).
				Placeholder(locales.AskAI()).Label(locales.AskAI())
			if in.Shortcut(ui.Cmd, ui.KeyEnter) {
				if q := strings.TrimSpace(ch.input); q != "" {
					ch.input = ""
					ch.err = ""
					ch.msgs = append(ch.msgs, aiChatMessage{Role: "user", Content: q})
					a.askAIFor(ch)
				}
			}
		})
	}
	a.aiQuotaLine(c)
}

// aiQuotaLine shows what is left of the allowance the answers spend, and
// what the last answer took, when either is known.
func (a *app) aiQuotaLine(c *ui.Context) {
	ch := a.ensureAI()
	p := a.pal
	var spans []ui.Span
	if ch.tokens > 0 {
		spans = append(spans, ui.Span{Text: locales.AiTokens(strconv.Itoa(ch.tokens))})
	}
	if q := ch.quota; q != nil {
		if len(spans) > 0 {
			spans = append(spans, ui.Span{Text: "  ·  "})
		}
		switch {
		case q.err != "":
			spans = append(spans, ui.Span{Text: q.err, Color: p.dangerFg})
		default:
			// What is left, as the percent magpie counts windows by.
			spans = append(spans, ui.Span{Text: locales.AiRemaining(q.provider, strconv.Itoa(int(math.Round(q.remaining))))})
		}
	}
	if len(spans) == 0 {
		return
	}
	ui.Row(c).Height(22).Padding(0, 8, 0, 8).AlignItems(ui.Center).Children(func() {
		ui.RichText(c, spans...).FontSize(10.5).TextColor(p.faint).SingleLine()
	})
}

// refreshAIQuota reads what is left of the allowance, once a minute rather
// than on every frame, which would ask the vendors each time.
func (a *app) refreshAIQuota() {
	ch := a.ensureAI()
	now := time.Now()
	if now.Sub(ch.quotaAt) < aiQuotaRefresh {
		return
	}
	ch.quotaAt = now
	client := a.newAIClient()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		q := client.readAIQuota(ctx)
		a.post(func() {
			ch.quota = q
			a.invalidate()
		})
	}()
}

// aiTurn shows one turn of the conversation: what the person asked on the
// right of the sidebar, what the model answered on its left, each in a box
// of its own.
func aiTurn(c *ui.Context, a *app, m aiChatMessage) {
	p := a.pal
	right := m.Role == "user"
	who, col, bg := "AI", p.accent, p.text.Alpha(0.05)
	if right {
		who, col, bg = "You", p.faint, p.accent.Alpha(0.12)
	}
	row := ui.Row(c).Gap(6)
	if right {
		row = row.Justify(ui.End)
	}
	row.Children(func() {
		box := ui.Column(c).MaxWidthPercent(86).Padding(8, 10).Gap(3).Radius(8).Background(bg)
		box.Children(func() {
			ui.Text(c, who).FontSize(10.5).FontWeight(600).TextColor(col).SingleLine()
			// The reasoning the model did comes first, in the faint of a
			// note, and stays under the answer once it comes.
			if !right && strings.TrimSpace(m.Thinking) != "" {
				ui.Column(c).Gap(2).Children(func() {
					ui.Text(c, locales.AiThinking()).FontSize(10).TextColor(p.faint).SingleLine()
					ui.Text(c, strings.TrimSpace(m.Thinking)).FontSize(11).TextColor(p.faint.Alpha(0.85)).ClipX()
				})
			}
			body := cmp.Or(strings.TrimSpace(m.Content), "…")
			if right {
				// What the person asks reads as it was typed, in the words
				// that hold it.
				ui.Text(c, body).FontSize(12.5).TextColor(p.text).ClipX()
				return
			}
			// An answer is Markdown, which the spans of a text paint.
			ui.RichText(c, aiMarkdownSpans(body, p, a.font.family, 12.5)...).FontSize(12.5).TextColor(p.text).ClipX()
		})
	})
}
