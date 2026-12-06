// Package tokens holds the Kit's token controls: a stable prefix for the
// provider's cache, tools on demand, compaction of long threads, and a token
// count for each model call.
package tokens

import (
	"fmt"
	"strings"
	"time"

	"google.golang.org/genai"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/agent/llmagent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/session/compaction"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/toolsearch"
)

// Context gives the parts of the prompt that change: the date and the memory.
type Context func(ctx agent.Context) string

// DateAndMemory is a Context with today's date and the memory text.
func DateAndMemory(now func() time.Time, memory func() string) Context {
	return func(agent.Context) string {
		var b strings.Builder
		fmt.Fprintf(&b, "Today is %s.", now().Format("Monday 2 January 2006"))
		if m := strings.TrimSpace(memory()); m != "" {
			b.WriteString("\n\nYour memory:\n")
			b.WriteString(m)
		}
		return b.String()
	}
}

// ContextTag marks the context part, so a test or a log can find it.
const ContextTag = "kit-context"

// StablePrefix is a BeforeModelCallback. The instruction and the tools stay
// fixed, so the provider can cache them. The date and the memory go after
// them, as the first content of the request, and never into the session.
func StablePrefix(c Context) llmagent.BeforeModelCallback {
	return func(ctx agent.Context, req *model.LLMRequest) (*model.LLMResponse, error) {
		text := strings.TrimSpace(c(ctx))
		if text == "" {
			return nil, nil
		}
		part := genai.NewPartFromText("<" + ContextTag + ">\n" + text + "\n</" + ContextTag + ">")
		req.Contents = append([]*genai.Content{{Role: genai.RoleUser, Parts: []*genai.Part{part}}}, req.Contents...)
		return nil, nil
	}
}

// Catalog is a fixed list of tools as an ADK toolset.
type Catalog []tool.Tool

func (Catalog) Name() string                                       { return "kit_catalog" }
func (c Catalog) Tools(agent.ReadonlyContext) ([]tool.Tool, error) { return c, nil }

// OnDemand gives the agent its core tools up front and the others behind
// search_tools. With search off, every tool goes up front. Give the agent the
// result only through llmagent.Config.Toolsets.
func OnDemand(all []tool.Tool, core []string, search bool) ([]tool.Toolset, error) {
	if !search {
		return []tool.Toolset{Catalog(all)}, nil
	}
	isCore := map[string]bool{}
	for _, n := range core {
		isCore[n] = true
	}
	var gated []string
	for _, t := range all {
		if !isCore[t.Name()] {
			gated = append(gated, t.Name())
		}
	}
	for n := range isCore {
		found := false
		for _, t := range all {
			found = found || t.Name() == n
		}
		if !found {
			return nil, fmt.Errorf("the core tool %s is not in the tool list", n)
		}
	}
	ts, err := toolsearch.New(Catalog(all), toolsearch.Config{CoreToolNames: core, GatedToolNames: gated})
	if err != nil {
		return nil, err
	}
	return []tool.Toolset{ts}, nil
}

// Compaction is the Kit's default: when a prompt reaches the token threshold,
// everything but the last events becomes a summary. Tail retention bounds the
// prompt; a sliding window alone only makes it smaller by a factor. With a
// model, the summary is a TeamSummarizer; with nil, ADK's default.
func Compaction(threshold, keep int, m model.LLM) (*compaction.Config, error) {
	if threshold <= 0 {
		threshold = 24000
	}
	if keep <= 0 {
		keep = 12
	}
	c := &compaction.Config{TokenThreshold: threshold, EventRetentionSize: keep}
	if m != nil {
		s, err := TeamSummarizer(m)
		if err != nil {
			return nil, err
		}
		c.Summarizer = s
	}
	return c, c.Validate()
}

// TeamSummaryLead starts the prompt of a TeamSummarizer.
const TeamSummaryLead = "This is a conversation between people on a team and an AI agent."

// teamSummaryPrompt is ADK's default summary prompt, changed for a channel. A
// channel runs for months with several people in it. ADK's prompt speaks of
// "the user", so a summary can join the owner and the brewer into one person,
// and then the agent no longer knows who asked for what.
const teamSummaryPrompt = TeamSummaryLead +
	" It can be a channel with several people or a personal chat with one person." +
	` In a channel, each message from a person starts with "From <email> (<role>):".` +
	" The history can start with an earlier summary. Write a summary of it for the agent.\n" +
	"RULES:\n" +
	`1. At the top, write the language of the conversation, for example "Language: English".\n` +
	"2. Keep the author of each request, decision and fact: write the email and the role." +
	` Never join two people into "the user".\n` +
	"3. List each open request: what was asked, by whom, and if it waits for an approval." +
	" Do not say that a person approved or rejected a request if the history does not show the decision.\n" +
	"4. List the exact names of the tools that the agent called.\n" +
	`5. Keep a section "Durable facts" with each concrete detail that a person gave:` +
	" names, SKUs, counts, ABV, dates, prices, the options that they chose, and their reasons." +
	" Copy each one verbatim. Carry forward each durable fact of an earlier summary without a change," +
	" also when it is old. Never drop or make general a durable fact. Drop narrative instead.\n" +
	"Keep the rest of the summary short.\n\n" + compaction.ConversationHistoryPlaceholder

// TeamSummarizer summarizes the older part of a conversation with the names
// of the people who wrote it. A summary that takes too long stops after a
// minute; the turn then goes on with the full history.
func TeamSummarizer(m model.LLM) (*compaction.LLMSummarizer, error) {
	return compaction.NewLLMSummarizer(compaction.LLMSummarizerConfig{Model: m, PromptTemplate: teamSummaryPrompt, Timeout: time.Minute})
}
