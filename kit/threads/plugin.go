package threads

import (
	"log/slog"
	"strings"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/plugin"
	"google.golang.org/genai"
)

// Recorder is a runner plugin. It records each turn in the thread list.
func (s *Store) Recorder() (*plugin.Plugin, error) {
	return plugin.New(plugin.Config{
		Name: "kit-threads",
		BeforeRunCallback: func(ic agent.InvocationContext) (*genai.Content, error) {
			sess := ic.Session()
			var text strings.Builder
			if c := ic.UserContent(); c != nil {
				for _, p := range c.Parts {
					text.WriteString(p.Text)
				}
			}
			if err := s.Touch(ic, sess.AppName(), sess.UserID(), sess.ID(), text.String()); err != nil {
				slog.Warn("threads: the thread was not kept", "err", err)
			}
			return nil, nil
		},
	})
}
