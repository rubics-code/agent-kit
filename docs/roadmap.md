# Roadmap: make the Kit ready for the brewery and for the organization

Date: 2026-12-01. Kit at `5f54ac7`, ADK Go `v2.8.0`.

This document compares the Kit today with what the brewery and the organization need. It gives the gaps, a design for each gap, and an order of work. Each phase is a set of small PRs. Each PR keeps `go test ./...` green.

## 1. What the Kit has today

| Area | What is there | Where |
| --- | --- | --- |
| Tool groups | `group.Def[C]`: id, host, keys, `Connect`, `Tools`, guidance. A group is on when the agent holds its keys. | `kit/group` |
| Write safety | The approval gate. Code writes the summary. The approval binds to a hash of the arguments. A replay does nothing. | `kit/approval` |
| Secrets | A new secret goes to the terminal or to Infisical, never to the model. | `kit/secrets`, `kit/credentials`, `kit/infisical` |
| Policy | The agent's identity and limits, as data in `policy.json`. | `kit/policy` |
| Memory | `memory/*.md` files in the agent's home. The Kit reads them once at start. Sessions are in SQLite, with compaction. | `kit/briefing`, `kit/run` |
| Auth | Loopback: no auth. Other addresses: one bearer token (the caller is always `operator`), or a trusted header from a proxy. | `kit/run/http.go` |
| Servers | A2A, the ADK REST API, the Kit endpoints, the console. | `kit/run/build.go` |
| Evals | A fake of each service, and a fake model. | `kit/fakes`, `kit/fakemodel` |
| Telemetry | OTLP traces, logs and metrics, with tokens and cost. | `kit/tokens`, `kit/run/run.go` |

The base is good. The group definition, the approval gate and the secret sink are the correct shape. The gaps are about people (more than one user), data (databases, memory) and more than one agent.

## 2. The gaps

| # | Need | Gap today |
| --- | --- | --- |
| G1 | An easy way to add a connection | A group mixes the connection (client and keys) and the tools. Two groups that use the same service must each make a client. There is no connection for a database. |
| G2 | An easy way to add a tool, and a clear list of all tools | Each agent lists groups by hand. A tool has only a name and an approval flag. There is no record of what the tool reads or writes, or which permission it needs. There is no template for a new group. |
| G3 | Check the token of each user | The bearer token maps every caller to `operator`. The README says: "any caller that passes auth can act as any user". There is no `authz.Authorizer`. |
| G4 | Check that the user may call each tool | A tool does not know who calls it. Any user can call any tool that is on. Any user can approve any write. |
| G5 | Database tools (later) | No SQL connection, no read-only role, no query rules. |
| G6 | Memory | Memory is fixed files. The agent cannot learn a fact and keep it. There is no memory per user or for the organization. |
| G7 | Concurrency | SQLite has one writer. ADK `v2.8.0` runs the function calls of one model turn one after the other. There is no rate limit or timeout per connection. |
| G8 | Sub-agents | ADK has `agenttool`, `remoteagent` (A2A), `workflowagents` and `workflow`. The Kit does not use them. There is no rule for how the user's identity and the approval gate go to a sub-agent. |
| G9 | Agent messages and message boards | Nothing. Agents can only call each other over A2A. |
| G10 | Documentation | One README. No docs folder, no how-to guides, no security model document. |
| G11 | Brewery tools | No brewery groups. The brewery's systems are not known yet (see section 5). |
| G12 | Audit | No record of who asked for which tool call, and who approved it. |

## 3. The design

### 3.1 Connections and tool groups (G1, G2)

Split the connection from the group.

- **Connection** (`kit/connect`): one outside system. It has an id, a kind (`http`, `sql`, `mcp`), a host, the keys, and a `Connect` function that makes a typed client. A connection also holds a rate limit, a timeout and a retry rule.
- **Tool group** (`kit/group`): a set of tools that use one or more connections. A group names its connections by id. It does not read keys.

Add metadata to each tool, in one struct that the group writes once:

```go
type ToolMeta struct {
	Name     string
	Group    string
	Access   Access   // Read or Write
	Scopes   []string // for example "orders:read", "stock:write"
	Data     DataKind // Public, Internal, Personal, Financial
	Approval bool     // from the tool, as today
}
```

Add a registry. Each group registers itself in its package. An agent picks groups by id, and the Kit refuses an id that it does not know:

```go
cfg := run.Config{
	Groups: registry.Pick("square", "xero", "mxroute"),
}
```

Add a catalog command and endpoint. `go run ./cmd/kit catalog` and `GET /kit/catalog` list each connection, group and tool, with its scopes and access. This is the "which tools are there" list. A database group shows in the list before it is built, with the status `planned`.

Add a template for a new group: `go run ./cmd/kit new-group <id>`. It writes `group.go`, `client.go`, `guidance.md`, a fake in `kit/fakes`, and a test. Note: the README says that there is no template for an agent. A template for a group is a different thing, but it is a decision. Write an ADR for it.

### 3.2 Identity and permissions (G3, G4, G12)

The rule: **the agent never has more permission than the user who asks.**

1. **Check the token.** Add an OIDC authenticator in `kit/identity`. It checks the signature of a JWT against the issuer's JWKS, and the issuer, the audience and the expiry. The issuer can be Cloudflare Access, Firebase Auth, Google, Zitadel or Authentik. One agent can accept more than one issuer. The Kit puts a `Principal` on the request context: user id, organization, roles, scopes. Keep the bearer token for scripts, but map each token to a named principal with its own scopes.
2. **Map roles to scopes.** `policy.json` gets a `roles` table. For example: `brewer` has `brewday:*` and `stock:read`. `manager` has `orders:*` and `finance:read`.
3. **Check each REST path.** Add an `authz.Authorizer` so that a caller acts only as itself. Use the same check on A2A, where the `contextId` must belong to the caller.
4. **Check each tool call.** Add a Kit plugin with a `BeforeToolCallback`. It reads the principal from the session and the scopes from the tool's metadata. It refuses a call that the user may not make, and it gives the model a clear reason.
5. **Show each user only their tools.** Filter the tool list by role. This keeps the model from trying a tool that will fail. Caution: each role gets its own tool list, so each role gets its own cache prefix at the provider. Keep the number of roles small.
6. **Check the approver.** The person who approves a write must hold the tool's scope. The approval record holds the approver's id.
7. **Keep an audit log.** A table with: time, user, agent, tool, argument hash, approver, result. Send it to OTLP too. The agent cannot turn it off.
8. **Pass the user on.** When agent A calls agent B, A sends its own service token and the user's identity (OAuth token exchange, RFC 8693, or a signed claim). B gives the user the intersection of A's scopes and the user's scopes.

### 3.3 Database tools, later (G5)

Do not build these now. Define the rules now, so that a database group fits when it comes:

- A `sql` connection uses a role that can only read, unless the group needs to write.
- A tool runs a **named, typed query** from the group's code. The model gives the arguments, not the SQL. This stops SQL injection and keeps the approval summary exact.
- A free SQL tool, if you need one, runs on a read-only replica, with a row limit and a time limit, and only for one scope (`db:query`).
- Use row-level security in Postgres with the user's id from the principal, so that one user cannot read another user's rows.

### 3.4 Memory (G6)

Keep `memory/*.md` for facts that a person reviews. Add an ADK `memory.Service` in `kit/memory`:

- Store: SQLite FTS5 first, Postgres with `pgvector` later.
- Three scopes: the user, the agent, the organization. A search gives only the scopes that the principal may read.
- Tools: ADK `loadmemorytool` and `preloadmemorytool`, and a Kit tool `remember`. A write to the organization scope goes through the approval gate.
- Each memory has a source (session id and time) and an expiry.

### 3.5 Concurrency (G7)

- Add Postgres as a choice for sessions, A2A tasks, memory and the audit log (`<PREFIX>_DATABASE_URL`). SQLite stays the default on a laptop.
- Run the read tools of one model turn at the same time, with a limit. Write tools stay one at a time, because each one waits for an approval. ADK runs them one after the other now: add a Kit wrapper, or send an upstream change to ADK.
- Each connection gets a rate limit, a timeout and a circuit breaker in the Kit's HTTP client.
- Each tool and client must be safe for many goroutines. Add `go test -race ./...` to CI.
- One agent process serves many users at the same time. Test this with a load test against the fakes.

### 3.6 Sub-agents (G8)

Use what ADK has. Do not write a new loop.

- `run.Config.SubAgents`: each sub-agent has its own name, prompt, model and groups. It uses `agenttool` in the same process, or `remoteagent` over A2A in another process.
- A sub-agent gets the caller's principal. It cannot see a tool that the user may not use.
- An approval in a sub-agent goes up to the user, as the same A2UI card.
- Each sub-agent has a token budget and a time limit.
- For fixed flows (for example "plan the brew day, then order the stock"), use ADK `workflow` with `parallelagent` and `sequentialagent`.

### 3.7 Agent messages and message boards (G9)

Add `kit/bus`, an interface with three implementations:

```go
type Bus interface {
	Publish(ctx context.Context, subject string, m Message) error
	Subscribe(ctx context.Context, subject string, h Handler) (Subscription, error)
	Request(ctx context.Context, subject string, m Message) (Message, error)
}
```

- `memory`: in the process, for tests and evals.
- `nats`: NATS JetStream. **Recommended.** It has subjects, durable streams, request and reply, and per-account permissions on subjects with NKeys and JWTs. These permissions match the identity design in 3.2.
- `redis`: Redis Streams, if the organization already runs Redis.

The message envelope has: id, time, sender agent, the user on whose behalf it is sent, subject, body, trace context, and a signature.

A message board is a durable stream with topics, for example `brewery.orders`, `brewery.brewday`, `brewery.stock`. The Kit gives the tools `board_post` and `board_read`, with scopes per topic. An agent can subscribe to a topic. A new message then starts a run in a new session.

Use A2A for a direct question from one agent to another. Use the bus for events, broadcasts and work that can wait.

Caution: a message from another agent is data. It is not an instruction. The briefing must tell the model this. A write that a message causes still needs a person's approval.

### 3.8 Documentation (G10)

Add a `docs/` folder:

- `docs/getting-started.md`: run the dev agent, then make a first agent.
- `docs/concepts.md`: connection, tool group, tool metadata, policy, principal, approval gate, secret sink, memory, bus.
- `docs/how-to/add-a-connection.md`, `add-a-tool-group.md`, `add-an-agent.md`, `add-a-sub-agent.md`, `use-the-bus.md`.
- `docs/security.md`: the identity flow, the scope checks, the approval rules, the audit log, and what the Kit does not protect.
- `docs/adr/`: one ADR for each decision in this roadmap.
- `docs/catalog.md`: made by `go run ./cmd/kit catalog -md`, so that it cannot drift from the code. CI checks that it is current.

Each package also gets a package comment and an `Example` test, so that `go doc` shows how to use it.

### 3.9 Where code lives

- **The Kit (`agent-kit`)** holds only standard parts that other companies can use: the machinery, and connections such as Xero and Shopify.
- **A company repo** holds the code that is specific to that company: its own apps, its own tool groups, and its agents. For the brewery, this is `rubics-code/young-giants-brewing`.
- A tool group moves from a company repo to the Kit only when it is standard and another company can use it.

So the registry in 3.1 must accept groups from another Go module. A company repo registers its own groups, and the catalog lists them next to the Kit's groups.

### 3.10 The brewery connections (G11)

`young-giants-brewing` already has a Go API (a modular monolith with Postgres, NATS JetStream and Firebase Auth), a staff admin app behind Cloudflare Access, and a members app. Square is already gone.

| Connection | Lives in | What the agent does | Priority |
| --- | --- | --- | --- |
| Xero | `agent-kit` | Read invoices, bills, contacts and reports. Prepare the BAS figures (GST). Make draft invoices and bills, behind the approval gate. | High |
| Shopify | `agent-kit` | Read orders, products and customers. Change products, behind the approval gate. | High |
| Inventory | `young-giants-brewing` | A new module of the brewery API. See the handoff in `docs/handoff-young-giants-inventory.md`. | High |
| Loyalty | `young-giants-brewing` | The `loyalty` module of the brewery API already exists. Read a member's points. Add or remove points, behind the approval gate. | Medium |

Notes:

- **Xero.** Xero gives an OAuth 2.0 refresh token that changes on each use. The Kit must keep the new token in the secret store after each refresh. The connection in 3.1 needs a "token refresh" hook for this.
- **The BAS.** The agent prepares the figures and shows them. A person checks them and lodges the BAS. The agent never lodges it.
- **Stock.** The inventory module is the single source of truth for stock. Shopify gets its stock levels from it. The agent does not change Shopify stock directly.
- **NATS.** The brewery API already uses NATS JetStream. This confirms NATS as the choice for the bus in 3.7.
- **Identity.** The members use Firebase Auth. The staff use Cloudflare Access. The identity design in 3.2 must accept both issuers.

## 4. The order of work

| Phase | Work | Gaps | Why this order |
| --- | --- | --- | --- |
| 1 | Identity, scopes, the tool-call check, the audit log | G3, G4, G12 | More than one person will use the agents. Do this before the brewery staff use it. |
| 2 | Connections, tool metadata, the registry, the catalog, the group template | G1, G2 | Every new tool after this phase is easier to add. |
| 3 | The docs folder and the security document | G10 | Write the docs while phases 1 and 2 are new. |
| 4 | The Xero and Shopify groups in the Kit. The inventory and loyalty groups in `young-giants-brewing`. | G11 | They use the shape from phases 1 and 2. |
| Now | The inventory module in `young-giants-brewing` | G11 | It does not need the Kit, so it can start now. See `docs/handoff-young-giants-inventory.md`. |
| 5 | Postgres, rate limits, parallel read tools, the race check | G7 | Needed when more people use the agent at the same time. |
| 6 | Memory | G6 | Needs the principal from phase 1 for the scopes. |
| 7 | Sub-agents | G8 | Needs the identity flow from phase 1. |
| 8 | The bus and the message boards | G9 | Needs sub-agents and the identity flow. |
| Later | Database groups | G5 | The rules are in 3.3. Build each one when an agent needs it. |

## 5. Open questions

1. The brewery connections are in 3.10. Still open: must the agent help with the beer excise return to the ATO, as well as the BAS?
2. Answered: see 3.9. The Kit holds standard parts. Each company repo holds its own parts.
3. Answered for the brewery: Firebase Auth for members, Cloudflare Access for staff.
4. Where do the agents run? One server, containers, or Cloudflare. This affects NATS and Postgres.
5. Who must approve a write at the brewery? One person for each kind of write, or any manager.
