package threads

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// DreamLead starts the prompt of a dream: the agent reads a channel again and
// writes what the team uses it for.
const DreamLead = "You keep the purpose of a team channel short and true."

// maxTranscript is the most characters of a channel that a dream reads: the
// newest messages win.
const maxTranscript = 24000

// Transcript writes the text of a channel's items for a dream: who wrote
// each message, newest last. It keeps the newest messages that fit.
func Transcript(items []Item) string {
	var lines []string
	n := 0
	for i := len(items) - 1; i >= 0; i-- {
		it := items[i]
		var line string
		switch it.Kind {
		case "user":
			who := it.Author
			if who == "" {
				who = "a person"
			}
			line = who + ": " + it.Text
		case "agent":
			line = "Agent: " + it.Text
		default:
			continue
		}
		line = strings.Join(strings.Fields(line), " ")
		if n+utf8.RuneCountInString(line) > maxTranscript {
			break
		}
		n += utf8.RuneCountInString(line)
		lines = append(lines, line)
	}
	for i, j := 0, len(lines)-1; i < j; i, j = i+1, j-1 {
		lines[i], lines[j] = lines[j], lines[i]
	}
	return strings.Join(lines, "\n")
}

// DreamPrompt asks the model for a channel's purpose. A purpose that a person
// wrote is a correction: the new purpose keeps what it says.
func DreamPrompt(t Thread, transcript string) string {
	var b strings.Builder
	b.WriteString(DreamLead)
	fmt.Fprintf(&b, " The channel is #%s.", t.Title)
	switch {
	case t.Purpose == "":
		b.WriteString(" It has no purpose yet.")
	case t.PurposeBy == "agent":
		fmt.Fprintf(&b, " Its purpose now, from your last reading: %q.", t.Purpose)
	default:
		fmt.Fprintf(&b, " Its purpose now, written by a person on the team: %q. Keep what the person wrote. Add only what the conversation clearly shows.", t.Purpose)
	}
	b.WriteString("\nRULES:\n" +
		"1. Write one paragraph of at most 300 characters, in the language of the conversation.\n" +
		"2. Say what the team uses the channel for and the work that it does there. Do not tell what happened, and do not name dates.\n" +
		"3. If the purpose now is still correct, write it again with no change.\n" +
		"4. Write the purpose only, with no lead-in and no quotes.\n\n" +
		"The conversation:\n")
	b.WriteString(transcript)
	return b.String()
}
