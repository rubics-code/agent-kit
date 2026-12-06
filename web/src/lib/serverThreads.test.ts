import { describe, expect, it } from "vitest";
import { displayName, merge, stale, toolWords } from "./serverThreads";
import type { Thread } from "./thread";

describe("server threads", () => {
  const local: Thread = { id: "a", agentId: "x", title: "Old title", items: [{ kind: "user", id: "u", text: "hi", at: 1 }], updatedAt: 10_000 };

  it("adds a thread from another device and takes the server's title and pin", () => {
    const out = merge([local], [
      { id: "a", kind: "chat", title: "Plants", pinned: true, createdAt: "", updatedAt: new Date(10_000).toISOString() },
      { id: "b", kind: "chat", title: "From the phone", pinned: false, createdAt: "", updatedAt: new Date(20_000).toISOString() },
    ], "x");
    expect(out.map((t) => [t.id, t.title, t.pinned])).toEqual([["a", "Plants", true], ["b", "From the phone", false]]);
    expect(stale(out[0]!)).toBe(false);
    expect(stale(out[1]!)).toBe(true);
  });

  it("finds a thread that changed on the server", () => {
    expect(stale({ ...local, serverAt: 30_000 })).toBe(true);
    expect(stale(local)).toBe(false);
  });

  it("drops a server thread that the server no longer sends, and keeps a new one", () => {
    const theirs: Thread = { ...local, id: "theirs", serverAt: 10_000 };
    const fresh: Thread = { ...local, id: "fresh" };
    const otherAgent: Thread = { ...local, id: "other", agentId: "y", serverAt: 10_000 };
    const out = merge([theirs, fresh, otherAgent], [
      { id: "mine", kind: "channel", title: "new-beers", pinned: false, createdAt: "", updatedAt: new Date(10_000).toISOString() },
    ], "x");
    expect(out.map((t) => t.id)).toEqual(["fresh", "other", "mine"]);
  });

  it("keeps a channel's purpose from the server", () => {
    const out = merge([{ ...local, id: "c", kind: "channel", serverAt: 10_000, purpose: "Old" }], [
      { id: "c", kind: "channel", title: "new-beers", purpose: "Add a new beer to Shopify and the POS.", pinned: false, createdAt: "", updatedAt: new Date(10_000).toISOString() },
      { id: "d", kind: "channel", title: "cold-room", purpose: "Count the kegs.", pinned: false, createdAt: "", updatedAt: new Date(10_000).toISOString() },
    ], "x");
    expect(out.map((t) => t.purpose)).toEqual(["Add a new beer to Shopify and the POS.", "Count the kegs."]);
  });

  it("names a member by the name, or by the email", () => {
    expect(displayName({ email: "matt@example.com", name: "Matt" })).toBe("Matt");
    expect(displayName({ email: "gregoryconnolly@example.com" })).toBe("Gregoryconnolly");
    expect(toolWords("shopify_set_stock")).toBe("shopify set stock");
  });
});
