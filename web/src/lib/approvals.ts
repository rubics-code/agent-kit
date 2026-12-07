// The approvals inbox: the requests that wait for a person, from any thread.
import type { Agent } from "./storage";
import { kitURL } from "./dashboard";
import type { Thread } from "./thread";

export type Request = {
  id: string;
  threadId: string;
  askedBy: string;
  tool: string;
  title?: string;
  summary: string;
  argsHash: string;
  args?: Record<string, unknown>;
  state: "pending" | "approved" | "rejected" | "expired";
  createdAt: string;
  decidedAt?: string;
  decidedBy?: string;
  reason?: string;
  result?: string;
  mayApprove: boolean;
  mine: boolean;
  waitsFor?: string;
};

export type Inbox = { requests: Request[]; waiting: number };

export async function fetchInbox(agent: Agent, pageOrigin: string, fetchFn: typeof fetch = (...a) => fetch(...a)): Promise<Inbox> {
  const res = await fetchFn(kitURL(agent, "/kit/approvals", pageOrigin));
  if (res.status === 404) return { requests: [], waiting: 0 };
  if (!res.ok) throw new Error(`the approvals answered ${res.status}`);
  const body = (await res.json()) as Partial<Inbox>;
  return { requests: body.requests ?? [], waiting: body.waiting ?? 0 };
}

export async function decideRequest(agent: Agent, id: string, approve: boolean, reason: string, pageOrigin: string, fetchFn: typeof fetch = (...a) => fetch(...a)): Promise<{ request?: Request; reply?: string }> {
  const res = await fetchFn(kitURL(agent, `/kit/approvals/${encodeURIComponent(id)}`, pageOrigin), {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ approve, reason }),
  });
  if (!res.ok && res.status !== 409) throw new Error((await res.text()).trim() || `the agent answered ${res.status}`);
  return (await res.json()) as { request?: Request; reply?: string };
}

// settled marks a request as decided in this browser's copy of the inbox, so
// that Approvals and the sidebar count stop to show it at once. The next
// fetch of the inbox gives who decided it and the result.
export function settled(inbox: Inbox | undefined, id: string, approve: boolean, at = new Date()): Inbox | undefined {
  const r = inbox?.requests.find((x) => x.id === id);
  if (!inbox || !r || r.state !== "pending") return inbox;
  const state: Request["state"] = approve ? "approved" : "rejected";
  return {
    waiting: r.mayApprove ? Math.max(0, inbox.waiting - 1) : inbox.waiting,
    requests: inbox.requests.map((x) => (x.id === id ? { ...x, state, decidedAt: at.toISOString() } : x)),
  };
}

// waitingIn gives the open requests of a thread that this person may approve.
export function waitingIn(inbox: Inbox | undefined, threadId: string): number {
  return (inbox?.requests ?? []).filter((r) => r.threadId === threadId && r.state === "pending" && r.mayApprove).length;
}

// cardView reads, from an approval card's A2UI messages, whether this
// person may approve it, and whom it waits for.
export function cardView(messages: unknown[]): { mayApprove: boolean; waitsFor?: string } {
  for (const m of messages as { updateComponents?: { components?: Record<string, unknown>[] } }[]) {
    for (const c of m.updateComponents?.components ?? []) {
      if (c.id === "root" && c.component === "Approval") {
        return { mayApprove: c.mayApprove !== false, waitsFor: typeof c.waitsFor === "string" ? c.waitsFor : undefined };
      }
    }
  }
  return { mayApprove: true };
}

// stateOf gives the inbox state of a thread's request, when the inbox knows it.
export function stateOf(inbox: Inbox | undefined, confirmationId: string): Request | undefined {
  return inbox?.requests.find((r) => r.id === confirmationId);
}

// threadTitle gives a request's thread title, when this browser has the thread.
export function threadTitle(threads: Thread[], id: string): string | undefined {
  return threads.find((t) => t.id === id)?.title;
}
