import { describe, expect, it } from "vitest";
import { openApprovals, rejection } from "./useConsole";
import type { Thread } from "./thread";

describe("a new message while a request waits", () => {
  it("finds only the requests with no answer", () => {
    const t = {
      items: [
        { kind: "approval", id: "a", confirmationId: "c1", approval: { argsHash: "h1" }, at: 1, messages: [] },
        { kind: "approval", id: "b", confirmationId: "c2", approval: { argsHash: "h2" }, decision: "approved", at: 2, messages: [] },
        { kind: "user", id: "u", text: "hi", at: 3 },
      ],
    } as unknown as Thread;
    expect(openApprovals(t)).toEqual([{ confirmationId: "c1", argsHash: "h1", mayApprove: true }]);
    expect(openApprovals(undefined)).toEqual([]);
  });

  it("rejects a request with the reason", () => {
    expect(rejection("c1", "h1")).toEqual({
      data: { id: "c1", name: "adk_request_confirmation", response: { confirmed: false, payload: { argsHash: "h1", reason: "the person sent a new message instead" } } },
      metadata: { adk_type: "function_response" },
    });
  });
});
