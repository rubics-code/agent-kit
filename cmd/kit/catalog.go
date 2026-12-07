package main

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/rubics-code/agent-kit/kit/group"
)

// Catalog is every registered group with its tools.
type Catalog struct {
	Groups []GroupEntry `json:"groups"`
}

// GroupEntry is one group of the catalog.
type GroupEntry struct {
	ID    string           `json:"id"`
	Name  string           `json:"name"`
	Host  string           `json:"host,omitempty"`
	Keys  []string         `json:"keys"`
	Tools []group.ToolMeta `json:"tools"`
}

// Build makes the catalog of the groups.
func Build(groups []group.Group) (Catalog, error) {
	c := Catalog{Groups: []GroupEntry{}}
	for _, g := range groups {
		tools, err := g.Catalog()
		if err != nil {
			return c, err
		}
		keys := g.Keys
		if keys == nil {
			keys = []string{}
		}
		c.Groups = append(c.Groups, GroupEntry{ID: g.ID, Name: g.Name, Host: g.Host, Keys: keys, Tools: tools})
	}
	return c, nil
}

// JSON writes the catalog as JSON.
func (c Catalog) JSON(w io.Writer) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(c)
}

// Markdown writes the catalog as a Markdown document.
func (c Catalog) Markdown(w io.Writer) error {
	var b strings.Builder
	b.WriteString("# The tool catalog\n\n")
	b.WriteString("<!-- The command `go run ./cmd/kit catalog > docs/catalog.md` writes this file. Do not change it by hand. -->\n\n")
	b.WriteString("This list gives each tool group of the Kit, and each tool with its access and the scopes that a caller needs. ")
	b.WriteString("An agent can replace the scopes of a tool with `run.Config.ToolScopes`. ")
	b.WriteString("A person must approve each tool that has \"yes\" in the Approval column.\n\n")
	b.WriteString("| Group | Id | Tools |\n| --- | --- | --- |\n")
	for _, g := range c.Groups {
		fmt.Fprintf(&b, "| [%s](#%s) | `%s` | %d |\n", g.Name, g.ID, g.ID, len(g.Tools))
	}
	for _, g := range c.Groups {
		fmt.Fprintf(&b, "\n<a id=\"%s\"></a>\n\n## %s (`%s`)\n\n", g.ID, g.Name, g.ID)
		if g.Host != "" {
			fmt.Fprintf(&b, "Host: `%s`.\n", g.Host)
		}
		if len(g.Keys) > 0 {
			fmt.Fprintf(&b, "Keys: `%s`.\n", strings.Join(g.Keys, "`, `"))
		}
		if g.Host != "" || len(g.Keys) > 0 {
			b.WriteString("\n")
		}
		b.WriteString("| Tool | Access | Scopes | Approval |\n| --- | --- | --- | --- |\n")
		for _, t := range g.Tools {
			approval := "no"
			if t.Approval {
				approval = "yes"
			}
			fmt.Fprintf(&b, "| `%s` | %s | `%s` | %s |\n", t.Name, t.Access, strings.Join(t.Scopes, "`, `"), approval)
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}
