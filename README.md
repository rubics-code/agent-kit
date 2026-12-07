# agent-kit

The machinery for an agent, in Go, on Google ADK Go v2: tool groups, the approval gate, secret delivery, key loading (env, Infisical Agent Vault, Infisical identity), the agent loop, a terminal chat, the Agent Console, and a container mode. An agent gives its config and its own tools. The Kit does the rest.

Each write tool goes through an approval gate: the operator sees a summary that code writes from the arguments, never the model, and must approve it. A new secret (a password, an API key) never goes into the conversation. It goes to the operator's terminal, or into Infisical.

Until 1.0, a minor version can break the interface.

## Layout

- `kit/`: the Kit packages. `identity` (who calls, and their scopes), `scopes` (the scope check for each tool call), `access` (the Cloudflare Access sign-in), `users` (the users and roles of a team), `audit` (the record of each tool call), `approval` (the approval gate), `a2ui` (A2UI cards over A2A), `taskstore` (A2A tasks in SQL), `dashboard`, `transcribe` and `fakemodel`.
- `kit/group` (the shape of a tool group), `kit/registry` (the groups by id) and `kit/groups` (the tool groups).
- `cmd/kit`: the tool for developers. `go run ./cmd/kit catalog` lists each group and tool.
- `cmd/devagent`: the dev agent. It serves A2A, the ADK REST API, the Kit endpoints and the console.
- `web/`: the Agent Console, a React and Vite client that renders A2UI. The Go binary serves the built console with `go:embed`. This is the only TypeScript in the repo.
- `spike/adk`: the ADK Go spike, its own Go module. The results are in `spike/adk/FINDINGS.md`.

The console holds no key. It talks to an agent only over A2A and the Kit endpoints, and the agent keeps its own keys.

`docs/clients.md` tells how a client connects to an agent, and gives the plan for other clients (a native app, Slack and Teams).

## An agent in Go

An agent is plain Go code that imports the Kit and calls `run.Run`. There is no `init` command and no template: add the tools one at a time, as you need them. `cmd/devagent` is an example.

```go
cfg := run.Config{
	Name:      "Example",
	Model:     "deepseek/deepseek-v4-flash-0731",
	Home:      "./home", // prompts/system.md, policy.json, memory/*.md
	Groups:    registry.MustPick("shopify", "mxroute"), // tool groups by id
	Tools:     func(k run.Kit) ([]tool.Tool, error) { /* the agent's own tools */ },
	CoreTools: []string{"list_notes", "write_note"},
}
log.Fatal(run.Run(context.Background(), cfg))
```

The tools are fixed at start. An agent never writes or changes its own tools at runtime: a tool changes only through a PR that a person reviews. Do not give an agent a toolset that loads tools at runtime (`mcptoolset`, `skilltoolset`), unless you pin it to a list that a person reviewed.

`run.Run` does this:

- It reads the keys in one of three modes: env, Agent Vault, or an Infisical identity (`IdentityFile`).
- It turns on the tool groups, puts each write tool behind the approval gate, and makes the briefing from the home.
- It keeps the instruction and the core tools fixed for the provider's cache. With `ToolSearch`, the other tools wait behind `search_tools`. A long thread is compacted.
- It serves A2A, the ADK REST API, the Kit endpoints (`/kit/info`, `/kit/whoami`, `/kit/dashboard`, `/kit/transcribe`) and the console.
- It checks the caller's scopes before each tool call, and writes each call to the audit log (see Auth and access).

| Variable | What it does |
| --- | --- |
| `<PREFIX>_HEADLESS=1` | Container mode: no terminal chat, `/healthz` on `<PREFIX>_HEALTH_ADDR` (default `:8080`), and a clean stop on SIGTERM. A new secret goes to the Infisical inbox folder, or is refused when there is no store. |
| `<PREFIX>_ADDR` | Where the console and A2A listen. Default `127.0.0.1:4141`. |
| `<PREFIX>_TOKEN` | The bearer token, when the address is not loopback. |
| `<PREFIX>_TRUSTED_HEADER` | A header that a trusted proxy sets with the user's name, when the address is not loopback. |
| `<PREFIX>_MODEL`, `<PREFIX>_DB` | Replace the model id and the database. The database is a SQLite file, or a `postgres://` URL. |
| `<PREFIX>_KEYS=user` | Use the caller's own keys, not the identity file. |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | Sends traces, logs and metrics over OTLP. Each model call adds its tokens (input, output, cached, reasoning) to `gen_ai.client.token.usage`, and its cost to `kit.llm.cost`. |

`<PREFIX>` is the agent's name in upper case, or `Config.EnvPrefix`.

On a laptop, the terminal chat starts only when stdin is a terminal. A new secret goes to that terminal, never to the model or a client.

## Postgres

Set `run.Config.DB` or `<PREFIX>_DB` to a `postgres://` URL, and the Kit keeps the sessions, the A2A tasks and the dashboard in Postgres. Use Postgres for an agent that holds business records, so that you can back them up and report on them. An error never shows the URL, because the URL can hold a password.

An agent's own tables go in the same database through `Kit.DB`. Put them in a schema of their own (for example `ops`), and keep their migrations in the agent's repo.

The store tests run on SQLite. To run them on Postgres too, set `KIT_TEST_POSTGRES` to a `postgres://` URL. Each test makes its own schema and drops it at the end. CI does this with a Postgres service.

## Model providers

OpenRouter sends one model id to many providers, and each provider has its own data policy. An agent that sees business data sets `run.Config.Providers` (package `kit/providers`):

```go
Providers: providers.Rules{DenyDataCollection: true, ZeroRetention: true},
```

The Kit adds the rules to the `provider` object of each model call and each speech-to-text call: `data_collection: "deny"`, `zdr: true`, and `only` when `Rules.Only` lists provider slugs. The rules win over the same keys in a request. When no provider of the model matches the rules, OpenRouter refuses the call, and the Kit does not try a provider outside the rules. Pick a model that has a provider which matches. The provider of each call is in the telemetry as `gen_ai.provider.name`.

## Tool groups in Go

Each group is in `kit/groups`. Each group registers itself by its id in `kit/registry`. Import `kit/groups/all` for its side effect, then pick the groups by id:

```go
import _ "github.com/rubics-code/agent-kit/kit/groups/all"

cfg.Groups = registry.MustPick("shopify", "mxroute")
```

`registry.Pick` refuses an id that it does not know, so a typo stops the agent at start. A company repo registers its own groups with `registry.Register` in an `init` function. The catalog then lists them next to the Kit's groups. You can also put a group value in `Config.Groups` directly.

A group is on when the agent holds its keys, or, in Agent Vault mode, when the session has a service for its host. Each group uses the Kit's HTTP client, so `HTTPS_PROXY` works. Each write tool is behind the approval gate, and code writes the approval text.

| Group | Package | Keys | Write tools |
| --- | --- | --- | --- |
| Cloudflare DNS | `kit/groups/cloudflare` | `CLOUDFLARE_API_TOKEN` | `cloudflare_create_dns_record` (MX and TXT only) |
| Cloudflare Registrar | `kit/groups/registrar` | `CLOUDFLARE_API_TOKEN` | `cloudflare_register_domain` (the approval holds the live price) |
| OpenRouter keys | `kit/groups/openrouter` | `OPENROUTER_MANAGEMENT_KEY` | `openrouter_create_key`, `openrouter_update_key` (the limit is at most `maxKeyLimitUsd`) |
| Infisical | `kit/groups/infisical` | the agent's secret store (`run.Config.Infisical`) | `infisical_create_random_secret` (in the policy's writable paths only) |
| MXroute | `kit/groups/mxroute` | `MXROUTE_SERVER`, `MXROUTE_USERNAME`, `MXROUTE_API_KEY` | `mxroute_add_domain`, `mxroute_create_mailbox`, `mxroute_reset_mailbox_password`, `mxroute_create_forwarder` |
| Shopify | `kit/groups/shopify` | `SHOPIFY_STORE`, and `SHOPIFY_CLIENT_ID` with `SHOPIFY_CLIENT_SECRET` (a Dev Dashboard app) or `SHOPIFY_ADMIN_TOKEN` | `shopify_set_stock`, `shopify_add_stock` (the approval binds to the stock it read), `shopify_create_product` and `shopify_create_metaobject` (always a draft), `shopify_publish_product`, `shopify_publish_metaobject` |

The Shopify group calls only the stores in `shopify.stores` in `policy.json`, for example `{"shopify": {"stores": ["example-dev.myshopify.com"]}}`. It refuses each other store before a call. With no list, it calls no store.

### The tool catalog

`docs/catalog.md` lists each group and each tool, with its access (read or write), the scopes that a caller needs, and whether a person must approve it. The command `go run ./cmd/kit catalog > docs/catalog.md` writes the file, and `go test ./...` fails when it is not current. Use `-json` for JSON.

A running agent gives its own catalog at `GET /kit/catalog`. That list also has the agent's own tools, and the scopes after `run.Config.ToolScopes`. These are the scopes that the Kit checks before each tool call.

A tool that makes a password or a key gives it to the secret sink, or to the secret store with `storeAt`. The model never sees the value.

## Evals and the console in another module

- `kit/fakes` has a fake of each service (Cloudflare, OpenRouter keys, MXroute, Infisical, Shopify) as an `httptest` server. An agent's evals run the real model against these fakes, so an eval never changes a real account.
- `run.Config.HTTPClient`, `Store` and `Secrets` replace the outside client, the secret store and the secret sink, for an eval. `tokens.Transport.Observe` gets the provider's usage of each model call.
- An agent in another module gets the Kit with no console build. Build the console from the same commit (`npm ci && npm run build` in `web/`), and give the folder in `run.Config.ConsoleDir` or `<PREFIX>_CONSOLE_DIR`.

## Approvals by role and the inbox

`users.Rules.Approve` names, for a write tool, the roles that may approve it. A request from another role then waits for one of them:

- The A2A interceptor refuses an approval from a person who may not give it, before it reaches the session. The person who asked may always withdraw (reject) the request.
- The `kit/inbox` plugin records each request (`kit_approvals`): who asked, the thread, the tool, a plain title (`approval.Prep.Title`), the summary, the decision and the tool's result.
- `GET /kit/approvals` lists the requests that the signed-in person may decide or asked for. `POST /kit/approvals/{id}` with `{"approve": true}` sends the decision into the asker's session, where the tool runs. A request expires after `Config.ApprovalTTL` (default 7 days).
- The console has an Approvals page with a badge, a dot on a thread with an open request, and cards that say "Waits for an owner" for a person who may not approve.

- When the tool runs, the scope guard checks again that the approver's role may approve it, and that the asker's role may use it. Each refusal goes to the audit log.

A tool with no `Approve` entry works as before: the person who asks approves. Without `run.Config.Access`, only the person who asked (or the local operator) may decide a request.
## Threads on the server

The `kit/threads` plugin records each conversation (owner, title, pin, last change) in `kit_threads`. The history stays in the agent's session.

- `GET /kit/threads`: the signed-in person's threads, pinned first.
- `PATCH /kit/threads/{id}` with `{"title"}` or `{"pinned"}`.
- `GET /kit/threads/{id}/messages`: the history as console items (text, tool chips, approvals and their decisions).

The console loads the list every 20 seconds, and loads a thread's history when another device or a decision in Approvals changed it.

## Channels

A channel is a team's shared conversation with the agent. Its session belongs to `channel:<id>`, and each message runs with the **speaker** (`inbox.WithSpeaker`): the role filter, the tool guard and the requests use the person who wrote it. Each message starts with `From <email> (<role>): `, so the model knows who speaks; the history shows the author.

A channel comes from a chat: in the console, **Pin as channel** turns a chat into a channel. The chat's history moves to the channel's session, and each of the person's messages gets the speaker line.

- `POST /kit/threads/{id}/channel` turns the person's chat into a channel with the same ID and title. The person is its first member.
- `POST /kit/channels` `{"title", "purpose", "members"}` makes an empty channel (the API only; the console does not use it).
- `POST /kit/channels/{id}/messages` `{"text"}` (one run at a time for each channel; the answer is the history).
- `GET /kit/channels/{id}/candidates` gives the users who are not members, for **Add people**.
- `POST /kit/channels/{id}/members` `{"email", "history"}` adds a user of the agent. With `"history": false`, the person sees only the messages from now. The agent still knows the earlier messages, and its turn context tells it not to repeat them to that person. With no `history`, the person sees the full history.
- `DELETE /kit/channels/{id}/members/{email}` (the last member stays).
- **Dream:** each night at `Config.DreamHour` (default 3 a.m. on the agent's clock; set `TZ` for the zone), the agent reads each channel that changed and writes its purpose again. A member can correct the purpose (`PATCH /kit/threads/{id}` `{"purpose"}`); the next dream keeps what the person wrote. `POST /kit/channels/{id}/dream` runs a dream now.
- `GET /kit/threads` lists the channels that the person is a member of, with the members. Only a member reads a channel.
- A request in a channel is decided in Approvals; the tool runs in the channel's session as the person who asked.

## Auth and access

Each request has a principal: the caller's id, roles and scopes (`kit/identity`). Each tool needs scopes, and the Kit checks them before each tool call (`kit/scopes`). The rule: an agent never has more permission than the user who asks.

**On a loopback address**, the caller is the local operator, who holds every scope. The agent refuses a browser request from another origin (unless the origin is in `Config.Origins`), a request for another host name (DNS rebinding), and a form post.

**On any other address**, the agent does not start without a way to sign in. The choices are:

- **Cloudflare Access, with users and roles** (`run.Config.Access`): for a small team. The agent keeps its users in its database, and an admin changes them with agent tools. See "Cloudflare Access, users and roles".
- **OIDC tokens**: the issuers in the policy's `access.issuers`. The Kit checks the signature against the issuer's keys, and the issuer, the audience and the expiry. Use it for Cloudflare Access, Firebase Auth or Google. The id of the principal starts with the issuer's name, for example `staff:sam@example.com`, so two issuers cannot give the same id.
- **Program tokens**: the policy's `access.tokens`. The policy holds only the SHA-256 of each token (`identity.HashToken`). The id is `token:<name>`.
- **The operator token**: `<PREFIX>_TOKEN` (32 characters or more). The id is `operator`.
- **A trusted header**: `<PREFIX>_TRUSTED_HEADER`, for example `X-Auth-Request-User`. Use it only behind a proxy that does the sign-in and removes the header from the client's request. When it is set, it is the only check.

A bad token stops the check. It never falls through to a weaker check.

### Roles and scopes

Put an `access` part in `policy.json`:

```json
{
  "access": {
    "issuers": [{"name": "staff", "issuer": "https://team.cloudflareaccess.com", "audience": "<aud tag>",
                 "jwks": "https://team.cloudflareaccess.com/cdn-cgi/access/certs",
                 "header": "Cf-Access-Jwt-Assertion", "userClaim": "email", "roles": ["staff"]}],
    "roles":  {"staff": ["inventory:read"], "manager": ["inventory:*", "xero:read"]},
    "users":  {"staff:sam@example.com": ["manager"]},
    "tokens": [{"name": "stock-bot", "sha256": "<hex>", "roles": ["staff"]}]
  }
}
```

Do not use this `access` part together with `run.Config.Access`. The agent does not start with both.

A scope pattern can end in `:*`, and `*` allows every scope. An unknown field, role or scope is an error at start, so a typo cannot give a permission. Without an `access` part, the agent is in single-operator mode: every caller who passes auth holds every scope. That is enough for one operator, and not for a team.

The default scopes of a tool:

| Tool | Scope |
| --- | --- |
| A tool of a group | `<group>:read`, or `<group>:write` when a person must approve it |
| An agent's own tool | `agent:read` or `agent:write` |
| `put_dashboard_card` | `dashboard:write` |
| `search_tools` | none |

A write tool can name its own scopes (`approval.Spec.Scopes`), and `run.Config.ToolScopes` replaces the scopes of any tool by name.

### What the Kit checks

- **Each tool call.** The caller must hold the tool's scopes. Otherwise the tool does not run, and the model gets the reason.
- **Each approval.** The check runs again when the tool runs with the answer. So the person who approves must hold the scope at that time.
- **Each session.** A caller acts only as its own user id, over the ADK REST API (`/api`) and over A2A. A caller cannot read another user's sessions or A2A tasks.
- **The audit log.** Each tool call goes to the `kit_audit` table and to slog (and so to OTLP): the time, the user, the tool, the hash of the arguments, the outcome (`denied`, `approval_requested`, `rejected`, `done`, `failed`) and the approver. The log is only added to, and an agent cannot turn it off.

`GET /kit/whoami` gives the caller's id, roles and scopes. `/healthz` listens on its own address and needs no auth.

### Cloudflare Access, users and roles

Cloudflare Access proves who a person is. The agent decides what that person may do:

```go
Access: &run.Access{
	TeamDomain: "example.cloudflareaccess.com", // <PREFIX>_ACCESS_TEAM
	Audience:   "<the application's AUD tag>",  // <PREFIX>_ACCESS_AUD
	Admin:      "you@example.com",              // <PREFIX>_ADMIN_EMAIL: the first admin
	Rules: users.Rules{
		Roles: []string{"admin", "owner", "brewer"}, // the first role is the admin
		Tools: map[string][]string{
			"count_stock":   {"brewer", "owner"},
			"group:shopify": {"owner"}, // every tool of a group
		},
	},
},
```

- The agent verifies the `Cf-Access-Jwt-Assertion` JWT itself: the signature (the team's keys, cached for an hour), the issuer, the audience (AUD tag) and the time. It never trusts the plain email header, so a request that reaches the agent by another path fails with 401.
- The agent keeps its own users in its database (`kit_users`): an email and one role. A person whom Access lets in, but who is not a user, gets 403 and a short message. An Access service token signs in with its common name.
- At start, when the agent has no admin, the Kit adds `Admin` as the first admin. The agent does not start without an admin.
- The admin role may use every tool. Another role may use a tool only when `Rules.Tools` names it for that tool or its group. `put_dashboard_card` and `search_tools` are for every role. A tool that no rule names is for the admin only.
- Each role gets its own tool list, so the model never sees a tool of another role. A call to such a tool is refused too.
- The admin has three user tools: `kit_list_users`, and `kit_put_user` and `kit_remove_user` behind the approval gate. The agent keeps at least one admin. Add a person to the Access policy too.
- Each user has their own sessions and A2A tasks. The ADK REST API refuses the sessions of another user (`authz.NewStrict`).
- The scope check, the approval check and the audit log above apply too. A signed-in user holds the scopes of the tools that their role may use. The Kit checks the role again for each call, also for the call that runs after an approval. So a user whose role changed cannot finish an older approval.
- `/kit/info` gives the caller's email, role and tools. `/kit/whoami` gives the principal, with the role and the scopes.

On a loopback address, Access is off: the caller is the local operator, with every tool, as before.

## Run the console on a laptop

You need Go 1.27 and Node 24.

1. Build the console:

   ```bash
   cd web && npm ci && npm run build && cd ..
   ```

2. Build the dev agent. The binary has the console in it:

   ```bash
   go build -o devagent ./cmd/devagent
   ```

3. Start the agent with the fake model. It needs no key and makes no provider calls:

   ```bash
   ./devagent -fake
   ```

4. Open `http://127.0.0.1:8080`. The agent that serves the page connects itself.

To use a real model, export `OPENROUTER_API_KEY` in the shell, then run `./devagent` with no `-fake`. Do not put the key in a file in the repo. The model is `deepseek/deepseek-v4-flash-0731` (`-model`), and hold-to-talk uses `google/gemini-3.5-flash-lite` (`-stt-model`). The data (sessions, tasks, notes, dashboard cards) is in `devagent.db` (`-db`).

To work on the console with live reload, start the agent, then run Vite. Vite sends `/a2a`, `/kit` and `/.well-known` to the agent:

```bash
./devagent -fake
```

```bash
cd web && npm run dev
```

Then open `http://127.0.0.1:5173`. To use an agent on another address, set `AGENT_URL` for Vite.

## Connect another agent

Use **Connect an agent** in the sidebar, and enter the agent's address. The agent must let the console's origin call it. For the dev agent, give the origins with `-origins`, for example `-origins http://127.0.0.1:8080`. The browser stores only the agent's name, address and A2A endpoint.

## Checks

| Command | What it does |
| --- | --- |
| `go test ./...` | The Kit packages, the dev agent, the embed handler, and a check that `docs/catalog.md` is current. |
| `npm test` in `web/` | vitest for the client logic and the Kit catalog. |
| `npm run e2e` in `web/` | Playwright against the dev agent with the fake model, through Vite: a desktop run, and a phone run (`e2e/phone.spec.ts`, Pixel 7 with touch). |
| `npm run e2e:embed` in `web/` | Playwright against one binary with the embedded console. Run `npm run build` first. |

No test calls a model provider. Notes on the bundle size and the open `npm audit` findings are in `web/README.md`.

## License

MIT
