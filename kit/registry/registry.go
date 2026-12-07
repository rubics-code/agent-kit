// Package registry holds the tool groups that an agent can pick by id.
//
// Each group package registers its group when the program imports it:
//
//	func init() { registry.Register(Group) }
//
// A company repo registers its own groups the same way, so the catalog
// lists them next to the Kit's groups. An agent then picks its groups:
//
//	import _ "github.com/rubics-code/agent-kit/kit/groups/all"
//
//	cfg.Groups = registry.MustPick("shopify", "mxroute")
//
// The registry refuses an id that it does not know, so a typo stops the
// agent at start.
package registry

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/rubics-code/agent-kit/kit/group"
)

var (
	mu     sync.RWMutex
	groups = map[string]group.Group{}
)

// Register adds a group. It panics when the id is empty or another group
// has the same id, because both are errors in the program.
func Register(g group.Group) {
	mu.Lock()
	defer mu.Unlock()
	if g.ID == "" {
		panic("registry: a group has no id")
	}
	if _, dup := groups[g.ID]; dup {
		panic(fmt.Sprintf("registry: two groups have the id %q", g.ID))
	}
	groups[g.ID] = g
}

// Pick gives the groups with these ids, in the same order. An id that the
// registry does not know, or an id two times, is an error.
func Pick(ids ...string) ([]group.Group, error) {
	mu.RLock()
	defer mu.RUnlock()
	out := make([]group.Group, 0, len(ids))
	seen := map[string]bool{}
	for _, id := range ids {
		g, ok := groups[id]
		if !ok {
			return nil, fmt.Errorf("no tool group has the id %q. The known ids are: %s", id, strings.Join(slices.Sorted(maps.Keys(groups)), ", "))
		}
		if seen[id] {
			return nil, fmt.Errorf("the group %q is in the list two times", id)
		}
		seen[id] = true
		out = append(out, g)
	}
	return out, nil
}

// MustPick is Pick for a program's start. It panics on an error.
func MustPick(ids ...string) []group.Group {
	out, err := Pick(ids...)
	if err != nil {
		panic(err)
	}
	return out
}

// All gives every registered group, sorted by id.
func All() []group.Group {
	mu.RLock()
	defer mu.RUnlock()
	out := make([]group.Group, 0, len(groups))
	for _, id := range slices.Sorted(maps.Keys(groups)) {
		out = append(out, groups[id])
	}
	return out
}
