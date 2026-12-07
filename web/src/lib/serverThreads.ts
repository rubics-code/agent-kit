// The threads that the agent keeps on the server: the list, a rename or a
// pin, and the history of a thread that this browser does not have.
import type { Agent } from "./storage";
import { kitURL } from "./dashboard";
import type { Item, Thread } from "./thread";

export type ServerThread = { id: string; kind: string; title: string; purpose?: string; purposeBy?: string; pinned: boolean; members?: string[]; seesFrom?: string; createdAt: string; updatedAt: string };

type ServerItem = {
  kind: "user" | "agent" | "tool" | "approval";
  id: string;
  author?: string;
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

export async function patchThread(agent: Agent, id: string, change: { title?: string; pinned?: boolean; purpose?: string }, pageOrigin: string, fetchFn: typeof fetch = (...a) => fetch(...a)): Promise<ServerThread> {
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
      return { kind: "user", id: s.id, text: s.text ?? "", at: s.at, author: s.author };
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
//
// A thread of this agent that came from the server and is not in the list
// now goes away: the person signed in is another person, or a member left a
// channel. A new thread that is not on the server yet stays.
export function merge(local: Thread[], server: ServerThread[], agentId: string): Thread[] {
  const onServer = new Set(server.map((s) => s.id));
  const kept = local.filter((t) => t.agentId !== agentId || t.serverAt === undefined || onServer.has(t.id));
  const byId = new Map(kept.map((t) => [t.id, t]));
  const out = [...kept];
  for (const s of server) {
    const t = byId.get(s.id);
    const updated = Date.parse(s.updatedAt);
    if (!t) {
      out.push({ id: s.id, agentId, title: s.title, items: [], updatedAt: updated, pinned: s.pinned, serverAt: updated, kind: kindOf(s), members: s.members, purpose: s.purpose, purposeBy: s.purposeBy, seesFrom: s.seesFrom });
      continue;
    }
    const i = out.indexOf(t);
    out[i] = { ...t, title: s.title, pinned: s.pinned, serverAt: updated, kind: kindOf(s), members: s.members, purpose: s.purpose, purposeBy: s.purposeBy, seesFrom: s.seesFrom };
  }
  return out;
}

// stale is true when the server has a newer history than this browser: the
// person used the thread on another device, or someone decided a request.
export function stale(t: Thread): boolean {
  return t.serverAt !== undefined && (t.items.length === 0 || t.serverAt > t.updatedAt + 2000);
}

function kindOf(s: ServerThread): "chat" | "channel" {
  return s.kind === "channel" ? "channel" : "chat";
}

// makeChannel turns a chat into a channel: a team's shared conversation with
// the agent. The chat's history comes with it.
export async function makeChannel(agent: Agent, id: string, pageOrigin: string, fetchFn: typeof fetch = (...a) => fetch(...a)): Promise<ServerThread> {
  const res = await fetchFn(kitURL(agent, `/kit/threads/${encodeURIComponent(id)}/channel`, pageOrigin), { method: "POST" });
  if (!res.ok) throw new Error((await res.text()).trim() || `the agent answered ${res.status}`);
  return ((await res.json()) as { thread: ServerThread }).thread;
}

// Candidate is a user of the agent who is not a member of the channel.
export type Candidate = { email: string; name?: string; role?: string };

export async function fetchCandidates(agent: Agent, id: string, pageOrigin: string, fetchFn: typeof fetch = (...a) => fetch(...a)): Promise<Candidate[]> {
  const res = await fetchFn(kitURL(agent, `/kit/channels/${encodeURIComponent(id)}/candidates`, pageOrigin));
  if (!res.ok) throw new Error(`the people answered ${res.status}`);
  return ((await res.json()) as { people?: Candidate[] }).people ?? [];
}

// postToChannel sends a message; the answer is the channel's history.
export async function postToChannel(agent: Agent, id: string, text: string, pageOrigin: string, fetchFn: typeof fetch = (...a) => fetch(...a)): Promise<Item[]> {
  const res = await fetchFn(kitURL(agent, `/kit/channels/${encodeURIComponent(id)}/messages`, pageOrigin), {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ text }),
  });
  if (!res.ok) throw new Error((await res.text()).trim() || `the agent answered ${res.status}`);
  return (((await res.json()) as { items?: ServerItem[] }).items ?? []).map(toItem);
}

// addMember adds a person. With history false, they see only the messages
// from now.
export async function addMember(agent: Agent, id: string, email: string, history: boolean, pageOrigin: string, fetchFn: typeof fetch = (...a) => fetch(...a)): Promise<ServerThread> {
  const res = await fetchFn(kitURL(agent, `/kit/channels/${encodeURIComponent(id)}/members`, pageOrigin), {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ email, history }),
  });
  if (!res.ok) throw new Error((await res.text()).trim() || `the agent answered ${res.status}`);
  return ((await res.json()) as { thread: ServerThread }).thread;
}

// Member is one member of a channel, with the name and the role.
export type Member = { email: string; name?: string; role?: string; approves?: string[]; approvesAll?: boolean };

export async function fetchMembers(agent: Agent, id: string, pageOrigin: string, fetchFn: typeof fetch = (...a) => fetch(...a)): Promise<Member[]> {
  const res = await fetchFn(kitURL(agent, `/kit/channels/${encodeURIComponent(id)}/members`, pageOrigin));
  if (!res.ok) throw new Error(`the members answered ${res.status}`);
  return ((await res.json()) as { members?: Member[] }).members ?? [];
}

export async function removeMember(agent: Agent, id: string, email: string, pageOrigin: string, fetchFn: typeof fetch = (...a) => fetch(...a)): Promise<void> {
  const res = await fetchFn(kitURL(agent, `/kit/channels/${encodeURIComponent(id)}/members/${encodeURIComponent(email)}`, pageOrigin), { method: "DELETE" });
  if (!res.ok) throw new Error((await res.text()).trim() || `the agent answered ${res.status}`);
}

// displayName is a member's name, or a name from the email.
export function displayName(m: Member): string {
  return m.name || shortName(m.email);
}

// toolWords says a tool name in words: "shopify_set_stock" → "shopify set stock".
export function toolWords(name: string): string {
  return name.replace(/_/g, " ");
}

// shortName is the part of an email before the @, for an author's name.
export function shortName(email: string): string {
  const n = email.split("@")[0] ?? email;
  return n.charAt(0).toUpperCase() + n.slice(1);
}
