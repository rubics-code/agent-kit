package run

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"

	"github.com/rubics-code/agent-kit/kit/threads"
)

// dream reads a channel again and keeps the purpose that the model writes. A
// channel with no messages keeps its purpose.
func (a *Agent) dream(ctx context.Context, t threads.Thread) error {
	unlock := lockChannel(t.ID)
	got, err := a.Sessions.Get(ctx, &session.GetRequest{AppName: a.appName, UserID: threads.ChannelUser(t.ID), SessionID: t.ID})
	unlock()
	if err != nil {
		return err
	}
	text := threads.Transcript(threads.Items(got.Session.Events().All()))
	if strings.TrimSpace(text) == "" {
		return a.threads.Dreamed(ctx, t.ID, "")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	req := &model.LLMRequest{Contents: []*genai.Content{genai.NewContentFromText(threads.DreamPrompt(t, text), genai.RoleUser)}}
	var out strings.Builder
	for resp, err := range a.model.GenerateContent(ctx, req, false) {
		if err != nil {
			return err
		}
		if resp != nil && resp.Content != nil {
			for _, p := range resp.Content.Parts {
				if !p.Thought {
					out.WriteString(p.Text)
				}
			}
		}
	}
	purpose := strings.Trim(strings.TrimSpace(out.String()), `"`)
	if r := []rune(purpose); len(r) > threads.MaxPurpose {
		purpose = string(r[:threads.MaxPurpose-1]) + "…"
	}
	return a.threads.Dreamed(ctx, t.ID, purpose)
}

// Dream reads each channel that changed since its last dream and writes its
// purpose again.
func (a *Agent) Dream(ctx context.Context) {
	ts, err := a.threads.ToDream(ctx)
	if err != nil {
		slog.Warn("dream: the channels could not be read", "err", err)
		return
	}
	for _, t := range ts {
		if ctx.Err() != nil {
			return
		}
		if err := a.dream(ctx, t); err != nil {
			slog.Warn("dream: the purpose was not written", "channel", t.ID, "err", err)
		}
	}
}

// dreamEachNight runs Dream once each night, in the hour of Config.DreamHour
// on the agent's clock, until ctx ends.
func (a *Agent) dreamEachNight(ctx context.Context) {
	hour := a.cfg.DreamHour
	if hour < 0 {
		return
	}
	if hour == 0 {
		hour = 3
	}
	last := ""
	tick := time.NewTicker(10 * time.Minute)
	defer tick.Stop()
	for {
		now := a.cfg.Now()
		if day := now.Format(time.DateOnly); now.Hour() == hour%24 && day != last {
			last = day
			a.Dream(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// dreamNow answers POST /kit/channels/{id}/dream for a member: the agent
// reads the channel again now, and the reply is the channel.
func (a *Agent) dreamNow(w http.ResponseWriter, r *http.Request) {
	t, ok := a.channelOf(w, r)
	if !ok {
		return
	}
	if err := a.dream(r.Context(), t); err != nil {
		http.Error(w, "the agent could not read the channel: "+err.Error(), http.StatusBadGateway)
		return
	}
	t, _ = a.threads.Get(r.Context(), a.owner(r), t.ID)
	writeJSON(w, http.StatusOK, map[string]any{"thread": t})
}
