# Handoff: the inventory module for Young Giants Brewing

Date: 2026-12-01. From: the agent-kit roadmap (`agent-kit/docs/roadmap.md`, sections 3.9 and 3.10).
For: a new session in `rubics-code/young-giants-brewing`.

## 1. The goal

Build an inventory system for the brewery. It tracks two kinds of stock:

- **Raw materials**: malt, hops, yeast, adjuncts, cans, kegs, labels.
- **Finished products**: each beer in each pack (a can, a 4-pack, a keg).

The staff use it from the admin app. Later, an agent on the agent-kit uses it through the API, with tools that live in this repo.

## 2. Decisions already made

1. **The code lives in this repo.** Code that is specific to Young Giants stays in `young-giants-brewing`. Code moves to `agent-kit` only when it is standard and other companies can use it.
2. **The inventory is a new module of the Go API**, `api/internal/inventory`. It follows the same pattern as `loyalty` and `catalog`. It is not a separate service.
3. **The OpenAPI file comes first.** Add the paths to `openapi/openapi.yaml`, then run `task gen`.
4. **Stock is the sum of the movements.** Each change in stock is one row in a movement ledger. The code never edits a stock number directly. A stock count adds an adjustment movement.
5. **The inventory is the single source of truth for stock.** Shopify gets its stock levels from the inventory. Nothing else changes Shopify stock.
6. **A person lodges the BAS.** Software can prepare figures. It never lodges a BAS or an excise return.

## 3. What is already in this repo

Read these before you start:

- `api/internal/catalog`: the beers. A finished product must point to a catalog beer. Do not copy the beer data.
- `api/internal/loyalty`: an example of a module with a service, a repository, HTTP handlers and e2e tests.
- `api/internal/platform`: the config (`YG_*` variables), the database and NATS.
- `api/migrations`: the database migrations.
- `apps/admin`: the staff admin app (React, Vite, TanStack Router, behind Cloudflare Access).
- `docs/shopify/`: the Shopify stores. Read `docs/shopify/test-environment.md` before you change store data.
- Shopify issue #229: the Shopify work that is in progress. The inventory sync must fit it.
- `TESTING.md`: the test strategy and the definition of done.

## 4. The data model (first outline)

Check this outline against the Linear page *Data Model & API Contract* before you write migrations.

| Table | What it holds |
| --- | --- |
| `inventory_items` | One raw material or one finished product. Columns: kind (`raw`, `finished`), name, unit (`kg`, `g`, `L`, `each`), SKU, catalog beer id (finished products only), Shopify variant id (finished products only), reorder level. |
| `inventory_locations` | The brewhouse, the cold room, the taproom, a warehouse. |
| `inventory_batches` | One brew: the recipe, the brew date, the volume in litres, the status (`planned`, `brewing`, `conditioning`, `packaged`, `closed`). |
| `inventory_recipes`, `inventory_recipe_lines` | The raw materials and the quantities for one batch of one beer. |
| `inventory_movements` | Each change: item, location, quantity (positive or negative), reason (`received`, `used_in_batch`, `packaged`, `sold`, `transferred`, `wasted`, `count_adjustment`), the batch id, the source (`admin`, `shopify`, `xero`, `agent`), the user id, and the time. Rows are never updated or deleted. |

Stock on hand is `SUM(quantity)` for each item and location. Add a read model or a view for this. Do not add a stock column that code edits.

The movement ledger also gives the volumes for a beer excise return to the ATO, if the brewery needs one later.

## 5. Events (NATS JetStream)

Publish an event for each movement, for example `inventory.movement.recorded`, and for each item that goes below its reorder level, `inventory.stock.low`. Use the same subject style and envelope as the other modules. Other modules and, later, the agents subscribe to these events.

## 6. The links to other systems

- **Shopify (after #229).**
  - The inventory sends the stock of each finished product to Shopify, by the Shopify variant id.
  - A Shopify order webhook adds a `sold` movement. Use the order id as an idempotency key, so a repeated webhook does not add a second movement.
- **Xero (later, not in this handoff).**
  - A Xero bill for raw materials adds a `received` movement.
  - The cost of goods sold can go to Xero as a journal, if the accountant wants it.
  - The Xero connection will live in `agent-kit`, because it is standard.

## 7. The API for the staff and for the agent

Write these paths in `openapi/openapi.yaml` under `/v1/admin/inventory/`. Each path needs a permission (scope) that the agent-kit can check later.

| Path | What it does | Scope |
| --- | --- | --- |
| `GET items`, `GET items/{id}` | List and read items, with stock on hand for each location. | `inventory:read` |
| `GET stock/low` | List the items below their reorder level. | `inventory:read` |
| `GET batches`, `GET batches/{id}` | List and read batches. | `inventory:read` |
| `GET movements` | Read the ledger, with filters (item, batch, reason, date). | `inventory:read` |
| `POST movements` | Record a movement. | `inventory:write` |
| `POST batches` | Plan a batch from a recipe. | `inventory:write` |
| `POST batches/{id}/start` | Start a batch. This adds a `used_in_batch` movement for each recipe line. | `inventory:write` |
| `POST batches/{id}/package` | Package a batch. This adds a `packaged` movement for each finished product. | `inventory:write` |
| `POST counts` | Record a stock count. This adds a `count_adjustment` movement for each difference. | `inventory:write` |

Each write must be safe to repeat with an idempotency key. An agent can send the same call two times.

## 8. The agent tools (later)

Do not build these now. They need phases 1 and 2 of the agent-kit roadmap (identity, scopes, and the tool registry).

When the agent-kit is ready, add the tool groups in this repo, for example in `agents/` or `api/agenttools/`:

- `inventory`: read tools for stock, batches and low stock. Write tools for movements and batches, behind the agent-kit approval gate.
- `loyalty`: read a member's points. Add or remove points, behind the approval gate.

These groups use the agent-kit `group.Def`, and they call this API over HTTP with a service token.

## 9. Out of scope for this handoff

- The Xero connection.
- The agent tool groups.
- The excise return.
- Purchase orders to suppliers.

## 10. Open questions for the brewery

1. Which locations hold stock?
2. Does the brewery count stock by item and location, or only by item?
3. Does the brewery track lot numbers for raw materials (for example, a hop lot)?
4. Which packs does the brewery sell (can sizes, multipacks, keg sizes)?
5. Does the taproom sell from the same stock as Shopify?

## 11. Done means

- The migrations, the module, the OpenAPI paths and the generated clients are in one or more PRs.
- `task check` passes.
- e2e tests cover these cases:
  - A batch start uses the correct raw materials.
  - A packaging run adds the finished products.
  - A stock count adds the correct adjustments.
  - A repeated Shopify webhook adds no second movement.
- The admin app has a stock page and a batch page.
- The Linear page *Data Model & API Contract* shows the new tables.

## 12. Suggested first steps

1. Read section 3, then the Linear pages *Architecture & Decisions* and *Data Model & API Contract*.
2. Ask the brewery the questions in section 10.
3. Write the OpenAPI paths and the migrations in one PR, for review.
4. Build the module with its e2e tests.
5. Build the admin pages.
6. Add the Shopify sync after #229 is merged.
