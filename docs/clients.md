# Clients of a Kit agent

This document tells how a client connects to a Kit agent today. It also gives the plan for other clients. The plan is one agent API and many clients.

## How an agent gets the web client today

### The source

The source of the Agent Console is in `web/`. It uses React, Vite and `@a2ui/react`. The Kit catalog is in `web/src/a2ui/kit.tsx`. The Go side writes the same components in `kit/a2ui`.

### The Go module has no built console

An agent in another repo gets the Kit as a Go module at a commit pseudo-version. The module holds the source in `web/`, but it has no built files. The reason is `web/.gitignore`: it leaves out `web/dist/*`, and keeps only `web/dist/.keep`. A Go module holds only the files in the commit, so the built files are not in the module.

The `ignore` setting in `go.mod` does not do this. It tells the Go tools to skip `node_modules` and `web/node_modules` only.

### The build and the runner

The package `web` (`web/embed.go`) embeds `web/dist` with `go:embed`. The runner in `kit/run` serves `web.Dist()` at `/` by default.

- **An agent in another repo.** In the module cache, `web/dist` has only `.keep`, so `web.Dist()` has no console. The agent's build copies `web/` from the Go module cache, and builds it with Vite (`npm ci && npm run build`). The agent then gives the built folder in `run.Config.ConsoleDir` or in `<PREFIX>_CONSOLE_DIR`. The runner serves that folder at `/`, from the same address as the agent API. PR 25 added this option.
- **`cmd/devagent` in this repo.** You build the console in `web/` first. Then `go build` embeds that build through `web.Dist()`, and the binary serves it. `devagent` does not set a console folder.

When the runner has no `index.html`, it serves a short page that tells you to build the console.

### What the client calls

The client talks only to the agent API:

- **The agent card** at `/.well-known/agent-card.json`. The card has the A2UI extension (`https://a2ui.org/a2a-extension/a2ui/v1.0`). Its `supportedCatalogIds` list the catalogs that the agent sends:
  - the Kit catalog, `https://github.com/rubics-code/agent-kit/catalogs/kit/v1`
  - the A2UI basic catalog, `https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json`
- **A2A JSON-RPC** at `/a2a`. Each request has the headers `A2A-Version: 1.0` and `X-A2A-Extensions` with the A2UI extension. The client gets the endpoint from the JSON-RPC interface in the card, and uses `/a2a` when the card has none.
- **A2UI messages** (`application/a2ui+json`) in A2A parts. They carry the approval card, forms and dashboard cards.
- **The Kit endpoints.** `/kit/dashboard` reads, adds and removes dashboard cards. `/kit/transcribe` changes a voice recording into text for hold-to-talk.

Each message from the client tells the agent which catalogs the client renders, in the metadata `a2uiRendererCapabilities`. The agent sends the approval card in the first catalog from its list that the client renders. A client that renders the Kit catalog gets the Kit approval card. A client that renders only the basic catalog gets the basic approval card.

The runner also serves the ADK REST API at `/api/`. The console does not use it.

### What the client does not do

The client holds no keys and calls no tools. The agent keeps its own keys, and the approval gate runs in the agent. The browser stores only the name, the address and the A2A endpoint of each agent, and the threads.

## A weak point, and a possible fix

The current method has two problems:

- Each agent build needs Node 24 to build the console.
- A client change gets to an agent only after a Kit bump.

**Proposal (not done):** commit the built console into a small Go package that uses `go:embed`, for example `kit/console`. An agent then imports it like other Go code. The agent build then needs no Node and no copy step. This document gives the proposal only. This change is not in the code.

## Other clients

All clients use the same agent API: the agent card, A2A, and A2UI messages.

- **A native macOS or iOS app.** A SwiftUI app with the A2UI SwiftUI renderer. It reads the agent card, uses A2A, and draws the same A2UI messages. One Swift code base can cover macOS and iOS.
- **Slack and Teams.** A gateway in front of the agent API, for example the Vercel Chat SDK. The gateway changes approval cards into Slack or Teams buttons.
- **A cheaper first Mac app.** Put the web console in a native window, with WKWebView or Tauri. This gives a dock icon, a menu and notifications, with no second renderer.

### What a native client must do that the web console does not

- **Kit components.** Each renderer must implement the components of the Kit catalog, for example the approval card and the dashboard card. For Swift, this is the largest part of the work. A client can start with the basic catalog only, because the agent then sends the basic approval card. But the dashboard cards and other Kit cards need the Kit catalog.
- **Auth.** The web console uses a loopback address, where the agent has no auth. On an address that is not loopback, the agent does not start without auth: a bearer token in `<PREFIX>_TOKEN`, or a trusted header in `<PREFIX>_TRUSTED_HEADER`. A native app can send the bearer token, and keeps it in the Keychain. The web console cannot send a bearer token, so it needs a proxy that sets the trusted header.
- **The agent address.** The JSON-RPC URL in the agent card is `http://` and the listen address of the agent. Behind a proxy, this URL can be wrong. A remote client must make sure that it calls the address that it connected to.
- **Approvals that wait.** The sessions and the A2A tasks are durable in SQL, so an operator can approve a call hours later. A native app can show a notification for an approval that waits.

### Where a native client lives

Keep a native client in its own repo. It needs only the agent card and the Kit catalog, not the Go Kit.
