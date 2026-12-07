// Package all registers every tool group of the Kit. Import it for its side
// effect, then pick groups by id with the registry package.
package all

import (
	_ "github.com/rubics-code/agent-kit/kit/groups/cloudflare"
	_ "github.com/rubics-code/agent-kit/kit/groups/infisical"
	_ "github.com/rubics-code/agent-kit/kit/groups/mxroute"
	_ "github.com/rubics-code/agent-kit/kit/groups/openrouter"
	_ "github.com/rubics-code/agent-kit/kit/groups/registrar"
	_ "github.com/rubics-code/agent-kit/kit/groups/shopify"
)
