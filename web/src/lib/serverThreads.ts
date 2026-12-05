// The threads that the agent keeps on the server: the list, a rename or a
// pin, and the history of a thread that this browser does not have.
import type { Agent } from "./storage";
import { kitURL } from "./dashboard";
import type { Item, Thread } from "./thread";

export type ServerThread = { id: string; kind: string; title: string; pinned: boolean; createdAt: string; updatedAt: string };

type ServerItem = {
  kind: "user" | "agent" | "tool" | "approval";
  id: string;
  at: number;
  text?: string;
  name?: string;
  state?: "running" | "done" | "waiting" | "failed" | "rejected";
  confirmationId?: string;
  approval?: { tool: string; title?: string; summary: string; argsHash: string; args: Record<string, unknown> };
  decision?: "approved" | "rejected";
};

export async function fetchThreads(agent: Agent, pageOrigin: string, fetchFn: typeof fetch = (...a) => fetch(...a)): Promise<ServerThread[]> {
  const res = await fetchFn(kitURL(agent, "/kit/threads", pageOrigin));
  if (res.status === 404) return [];
  if (!res.ok) throw new Error(`the threads answered ${res.status}`);
  return ((await res.json()) as { threads?: ServerThread[] }).threads ?? [];
}

export async function patchThread(agent: Agent, id: string, change: { title?: string; pinned?: boolean }, pageOrigin: string, fetchFn: typeof fetch = (...a) => fetch(...a)): Promise<ServerThread> {
  const res = await fetchFn(kitURL(agent, `/kit/threads/${encodeURIComponent(id)}`, pageOrigin), {
    method: "PATCH",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(change),
  });
  if (!res.ok) throw new Error((await res.text()).trim() || `the agent answered ${res.status}`);
  return ((await res.json()) as { thread: ServerThread }).thread;
}

export async function fetchHistory(agent: Agent, id: string, pageOrigin: string, fetchFn: typeof fetch = (...a) => fetch(...a)): Promise<Item[]> {
  const res = await fetchFn(kitURL(agent, `/kit/threads/${encodeURIComponent(id)}/messages`, pageOrigin));
  if (!res.ok) throw new Error(`the history answered ${res.status}`);
  const items = ((await res.json()) as { items?: ServerItem[] }).items ?? [];
  return items.map(toItem);
}

function toItem(s: ServerItem): Item {
  switch (s.kind) {
    case "user":
      return { kind: "user", id: s.id, text: s.text ?? "", at: s.at };
    case "agent":
      return { kind: "agent", id: s.id, text: s.text ?? "", at: s.at };
    case "tool":
      return { kind: "tool", id: s.id, name: s.name ?? "tool", state: s.state ?? "done", at: s.at };
    case "approval":
      return { kind: "approval", id: s.id, confirmationId: s.confirmationId ?? "", messages: [], approval: s.approval, decision: s.decision, at: s.at };
  }
}

// merge puts the server's list into the local threads: a new thread from
// another device, and the title and the pin of each thread.
export function merge(local: Thread[], server: ServerThread[], agentId: string): Thread[] {
  const byId = new Map(local.map((t) => [t.id, t]));
  const out = [...local];
  for (const s of server) {
    const t = byId.get(s.id);
    const updated = Date.parse(s.updatedAt);
    if (!t) {
      out.push({ id: s.id, agentId, title: s.title, items: [], updatedAt: updated, pinned: s.pinned, serverAt: updated });
      continue;
    }
    const i = out.indexOf(t);
    out[i] = { ...t, title: s.title, pinned: s.pinned, serverAt: updated };
  }
  return out;
}

// stale is true when the server has a newer history than this browser: the
// person used the thread on another device, or someone decided a request.
export function stale(t: Thread): boolean {
  return t.serverAt !== undefined && (t.items.length === 0 || t.serverAt > t.updatedAt + 2000);
}
