import { describe, expect, it } from "vitest";
import { cardView, settled, waitingIn, type Inbox } from "./approvals";

describe("approvals", () => {
  it("reads the view of a card", () => {
    const msgs = [{ createSurface: {} }, { updateComponents: { components: [{ id: "root", component: "Approval", mayApprove: false, waitsFor: "an owner" }] } }];
    expect(cardView(msgs)).toEqual({ mayApprove: false, waitsFor: "an owner" });
    expect(cardView([])).toEqual({ mayApprove: true });
  });

  it("counts the open requests in a thread that this person may approve", () => {
    const inbox = {
      waiting: 2,
      requests: [
        { id: "a", threadId: "t1", state: "pending", mayApprove: true },
        { id: "b", threadId: "t1", state: "pending", mayApprove: false },
        { id: "c", threadId: "t1", state: "approved", mayApprove: true },
        { id: "d", threadId: "t2", state: "pending", mayApprove: true },
      ],
    } as unknown as Inbox;
    expect(waitingIn(inbox, "t1")).toBe(1);
    expect(waitingIn(undefined, "t1")).toBe(0);
  });

  it("marks a request as decided in this browser's inbox", () => {
    const inbox = {
      waiting: 1,
      requests: [
        { id: "a", threadId: "t1", state: "pending", mayApprove: true },
        { id: "b", threadId: "t1", state: "pending", mayApprove: false },
      ],
    } as unknown as Inbox;
    const at = new Date("2026-12-08T10:00:00Z");
    const out = settled(inbox, "a", true, at)!;
    expect(out.waiting).toBe(0);
    expect(out.requests[0]).toMatchObject({ id: "a", state: "approved", decidedAt: at.toISOString() });
    expect(waitingIn(out, "t1")).toBe(0);
    expect(settled(inbox, "b", false, at)!.waiting).toBe(1);
    expect(settled(out, "a", false, at)).toBe(out);
    expect(settled(inbox, "x", true, at)).toBe(inbox);
    expect(settled(undefined, "a", true, at)).toBeUndefined();
  });
});
