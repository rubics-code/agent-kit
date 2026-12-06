// The agent's info, and the People page of the admin.
import type { Agent } from "./storage";
import { kitURL } from "./dashboard";

export type Info = {
  name?: string;
  user?: string;
  role?: string;
  admin?: boolean;
  signOut?: string;
  console?: { singleAgent?: boolean };
};

export async function fetchInfo(base: string, fetchFn: typeof fetch = (...a) => fetch(...a)): Promise<Info> {
  const res = await fetchFn(new URL("/kit/info", base).toString());
  if (!res.ok) return {};
  return (await res.json()) as Info;
}

export type Person = { email: string; name?: string; role: string; createdAt: string; updatedAt: string };
export type Rights = { use: boolean; approve: boolean };
export type ToolRights = { name: string; write?: boolean; group?: string; roles: Record<string, Rights> };
export type People = { users: Person[]; roles: string[]; admin?: string; tools: ToolRights[]; you?: string };

export async function fetchPeople(agent: Agent, pageOrigin: string, fetchFn: typeof fetch = (...a) => fetch(...a)): Promise<People> {
  const res = await fetchFn(kitURL(agent, "/kit/people", pageOrigin));
  if (!res.ok) throw new Error((await res.text()).trim() || `the agent answered ${res.status}`);
  return (await res.json()) as People;
}

export async function putPerson(agent: Agent, email: string, role: string, pageOrigin: string, fetchFn: typeof fetch = (...a) => fetch(...a)): Promise<void> {
  const res = await fetchFn(kitURL(agent, "/kit/people", pageOrigin), {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ email, role }),
  });
  if (!res.ok) throw new Error((await res.text()).trim() || `the agent answered ${res.status}`);
}

// setName gives a person a display name. "" removes it.
export async function setName(agent: Agent, email: string, name: string, pageOrigin: string, fetchFn: typeof fetch = (...a) => fetch(...a)): Promise<void> {
  const res = await fetchFn(kitURL(agent, "/kit/people", pageOrigin), {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ email, name }),
  });
  if (!res.ok) throw new Error((await res.text()).trim() || `the agent answered ${res.status}`);
}

export async function removePerson(agent: Agent, email: string, pageOrigin: string, fetchFn: typeof fetch = (...a) => fetch(...a)): Promise<void> {
  const res = await fetchFn(kitURL(agent, `/kit/people/${encodeURIComponent(email)}`, pageOrigin), { method: "DELETE" });
  if (!res.ok) throw new Error((await res.text()).trim() || `the agent answered ${res.status}`);
}

// area gives a tool's area for the table: its group, or the agent's own
// tools by their name's first word.
export function area(t: ToolRights): string {
  if (t.group) return t.group;
  const first = t.name.split("_")[0] ?? t.name;
  return first === "kit" ? "users" : first;
}

// rightsText says in words what a role may do with a tool.
export function rightsText(r: Rights | undefined, approvers: string[], write = true): string {
  if (!r || !r.use) return "No";
  if (!write) return "Read";
  if (r.approve) return "Use · approve";
  return approvers.length > 0 ? `Use · ${approvers.join(" or ")} approves` : "Use";
}
