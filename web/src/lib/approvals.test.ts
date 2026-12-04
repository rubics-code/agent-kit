import { describe, expect, it } from "vitest";
import { cardView, waitingIn, type Inbox } from "./approvals";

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
});
