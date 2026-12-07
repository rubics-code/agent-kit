import { useCallback, useEffect, useRef, useState } from "react";
import type { ActionPayload } from "@a2ui/web_core";
import { A2AClient, A2UI_MIME, endpointFor, fetchCard, newId, rendersA2UI, userMessage, type Part } from "./a2a";
import { catalogIds } from "./catalogIds";
import { agentId, loadAgents, loadThreads, otherUser, saveAgents, saveThreads, upsertAgent, type Agent } from "./storage";
import { addCard, cardIdFor, fetchCards, removeCard, sortCards, type DashCard } from "./dashboard";
import { addError, addUser, applyEvent, decide, markOnDashboard, newThread, type Thread } from "./thread";
import { cardView, decideRequest, fetchInbox, settled, type Inbox } from "./approvals";
import { fetchInfo, type Info } from "./people";
import { addMember, fetchCandidates, fetchHistory, fetchMembers, fetchThreads, merge, makeChannel, patchThread, postToChannel, removeMember, stale } from "./serverThreads";

export type Route = { name: "thread" | "dashboard" | "connect" | "approvals" | "people"; threadId?: string };

export function parseRoute(hash: string): Route {
  const [, name, id] = hash.replace(/^#/, "").split("/");
  if (name === "dashboard" || name === "connect" || name === "approvals" || name === "people") return { name };
  if (name === "t" && id) return { name: "thread", threadId: id };
  return { name: "thread" };
}

const SELECTED = "console.selected.v1";

// useConsole holds the agents, the threads, and the A2A calls.
export function useConsole() {
  const [agents, setAgents] = useState<Agent[]>(() => loadAgents());
  const [threads, setThreads] = useState<Thread[]>(() => loadThreads());
  const [selected, setSelected] = useState<string | undefined>(() => localStorage.getItem(SELECTED) ?? undefined);
  const [route, setRoute] = useState<Route>(() => parseRoute(location.hash));
  const [draftId, setDraftId] = useState(() => newId());
  const [busy, setBusy] = useState<Record<string, boolean>>({});
  const [cards, setCards] = useState<DashCard[]>([]);
  const [dashError, setDashError] = useState<string>();
  const [dashTick, setDashTick] = useState(0);
  const [inbox, setInbox] = useState<Inbox>();
  const [info, setInfo] = useState<Info>({});
  const [inboxError, setInboxError] = useState<string>();
  const threadsRef = useRef(threads);
  threadsRef.current = threads;
  // The requests that this person decided in this browser, for a short time.
  // An inbox fetch that the server answered before it kept the decision
  // must not show them as open again.
  const decidedRef = useRef(new Map<string, { approve: boolean; at: number }>());
  const settle = useCallback((id: string, approve: boolean) => {
    decidedRef.current.set(id, { approve, at: Date.now() });
    setInbox((b) => settled(b, id, approve));
  }, []);

  useEffect(() => { saveThreads(threads); }, [threads]);
  useEffect(() => { saveAgents(agents); }, [agents]);
  useEffect(() => {
    if (selected) localStorage.setItem(SELECTED, selected);
  }, [selected]);
  useEffect(() => {
    const on = () => setRoute(parseRoute(location.hash));
    addEventListener("hashchange", on);
    return () => removeEventListener("hashchange", on);
  }, []);

  // The agent that serves this page connects itself, and says who is signed
  // in and whether the console is for this agent only.
  useEffect(() => {
    const base = location.origin;
    fetchInfo(base).then(setInfo).catch(() => {});
    fetchCard(base)
      .then((card) => {
        const a: Agent = { id: agentId(base), name: card.name, base, endpoint: endpointFor(card, base, base), description: card.description, a2ui: rendersA2UI(card), connectedAt: Date.now() };
        setAgents((list) => upsertAgent(list, a));
        setSelected((s) => s ?? a.id);
      })
      .catch(() => {});
  }, []);

  const single = info.console?.singleAgent === true;
  const served = agents.find((a) => a.id === agentId(location.origin));
  const agent = single ? served : (agents.find((a) => a.id === selected) ?? agents[0]);
  const routed = route.threadId ? threads.find((t) => t.id === route.threadId) : undefined;
  const thread = routed ?? (route.threadId ? undefined : threads.find((t) => t.id === draftId));
  const threadId = routed?.id ?? draftId;

  const update = useCallback((id: string, f: (t: Thread) => Thread) => {
    setThreads((list) => list.map((t) => (t.id === id ? f(t) : t)));
  }, []);

  const run = useCallback(
    async (a: Agent, id: string, parts: Part[], taskId?: string) => {
      setBusy((b) => ({ ...b, [id]: true }));
      try {
        const client = new A2AClient(a.endpoint);
        for await (const ev of client.stream(userMessage(id, parts, a.a2ui ? catalogIds : [], taskId))) {
          update(id, (t) => applyEvent(t, ev, Date.now()));
        }
      } catch (e) {
        update(id, (t) => addError(t, `The agent did not answer: ${e instanceof Error ? e.message : String(e)}`, Date.now()));
      } finally {
        setBusy((b) => ({ ...b, [id]: false }));
        setDashTick((n) => n + 1);
      }
    },
    [update],
  );

  // send puts the text in the current thread. With "to", it starts a new
  // thread with that agent and stays on the page (the dashboard ask bar).
  const send = useCallback(
    (text: string, opts: { voice?: boolean; to?: Agent } = {}) => {
      const target = opts.to ?? agent;
      if (!target) return undefined;
      const id = opts.to ? newId() : threadId;
      const now = Date.now();
      setThreads((list) => {
        const t = list.find((x) => x.id === id) ?? newThread(id, target.id, now);
        const rest = list.filter((x) => x.id !== id);
        const added = addUser(t, text, now, opts.voice);
        if (t.kind === "channel" && info.user) {
          const last = added.items.at(-1);
          if (last && last.kind === "user") last.author = info.user;
        }
        return [...rest, added];
      });
      if (!opts.to) {
        if (!route.threadId) location.hash = `#/t/${id}`;
        setDraftId(newId());
      }
      const before = threadsRef.current.find((x) => x.id === id);
      // A channel: the agent answers in the channel's own session, with the
      // writer's role. The answer is the channel's history.
      if (before?.kind === "channel" && !opts.to) {
        void (async () => {
          setBusy((b) => ({ ...b, [id]: true }));
          try {
            const items = await postToChannel(target, id, text, location.origin);
            update(id, (t) => ({ ...t, items, updatedAt: Date.now() }));
          } catch (e) {
            update(id, (t) => addError(t, e instanceof Error ? e.message : String(e), Date.now()));
          } finally {
            setBusy((b) => ({ ...b, [id]: false }));
            setDashTick((n) => n + 1);
          }
        })();
        return id;
      }
      const all = openApprovals(before);
      // A request that this person may approve is withdrawn by a new
      // message. A request that waits for another person stays open in
      // Approvals.
      const mine = all.filter((o) => o.mayApprove);
      void (async () => {
        const pending = before?.pendingTaskId;
        // A request that waits for approval holds the task, and the agent
        // drops a text that arrives with it. So a new message first rejects
        // each open request, then goes on its own.
        if (mine.length > 0 && pending) {
          const now2 = Date.now();
          update(id, (x) => mine.reduce((acc, o) => decide(acc, o.confirmationId, "rejected", now2), x));
          await run(target, id, mine.map((o) => rejection(o.confirmationId, o.argsHash)), pending);
        }
        // A text never goes into a task that waits for an answer: the agent
        // drops it there. It starts a new task in the same thread.
        await run(target, id, [{ text }], undefined);
      })();
      return id;
    },
    [agent, threadId, route.threadId, run, update, info.user],
  );

  const action = useCallback(
    (a: ActionPayload) => {
      const t = threadsRef.current.find((x) => x.id === threadId);
      if (!agent || !t) return;
      const confirmationId = a.context.confirmationId;
      if (typeof confirmationId === "string" && (a.name === "kit.approve" || a.name === "kit.reject")) {
        update(t.id, (x) => decide(x, confirmationId, a.name === "kit.approve" ? "approved" : "rejected", Date.now()));
        // Approvals and the sidebar count stop to show the request at once.
        // The inbox loads again when the run ends.
        settle(confirmationId, a.name === "kit.approve");
      }
      const msg = { version: "1.0", action: { name: a.name, surfaceId: a.surfaceId, sourceComponentId: a.sourceComponentId, timestamp: a.timestamp, context: a.context } };
      void run(agent, t.id, [{ data: [msg], metadata: { mimeType: A2UI_MIME } }], t.pendingTaskId);
    },
    [agent, threadId, run, update, settle],
  );

  // decideDirect answers a confirmation without A2UI, for an agent that sent no card.
  const decideDirect = useCallback(
    (confirmationId: string, approve: boolean) => {
      const t = threadsRef.current.find((x) => x.id === threadId);
      const item = t?.items.find((i) => i.kind === "approval" && i.confirmationId === confirmationId);
      if (!agent || !t || !item || item.kind !== "approval") return;
      settle(confirmationId, approve);
      if (t.kind === "channel") {
        // A channel's request is decided in the inbox, as the person who clicks.
        void decideRequest(agent, confirmationId, approve, "", location.origin)
          .then(() => fetchHistory(agent, t.id, location.origin))
          .then((items) => update(t.id, (x) => ({ ...x, items, updatedAt: Date.now() })))
          .catch((e: unknown) => update(t.id, (x) => addError(x, e instanceof Error ? e.message : String(e), Date.now())))
          // Load the inbox again: the server has the decision now.
          .finally(() => setDashTick((n) => n + 1));
        return;
      }
      update(t.id, (x) => decide(x, confirmationId, approve ? "approved" : "rejected", Date.now()));
      const part: Part = {
        data: { id: confirmationId, name: "adk_request_confirmation", response: { confirmed: approve, payload: { argsHash: item.approval?.argsHash } } },
        metadata: { adk_type: "function_response" },
      };
      void run(agent, t.id, [part], t.pendingTaskId);
    },
    [agent, threadId, run, update, settle],
  );

  const newThreadNow = useCallback(() => {
    setDraftId(newId());
    location.hash = "#/";
  }, []);

  const selectAgent = useCallback((id: string) => {
    setSelected(id);
    setDraftId(newId());
    location.hash = "#/";
  }, []);

  const connect = useCallback((a: Agent) => {
    setAgents((list) => upsertAgent(list, a));
    setSelected(a.id);
    setDraftId(newId());
    location.hash = "#/";
  }, []);

  const removeAgent = useCallback((id: string) => {
    setAgents((list) => list.filter((a) => a.id !== id));
    setSelected((s) => (s === id ? undefined : s));
  }, []);

  const refreshCards = useCallback(async () => {
    const results = await Promise.allSettled(agents.map((a) => fetchCards(a, location.origin)));
    setCards(sortCards(results.flatMap((r) => (r.status === "fulfilled" ? r.value : []))));
    const bad = results.find((r) => r.status === "rejected");
    setDashError(bad && bad.status === "rejected" ? String(bad.reason instanceof Error ? bad.reason.message : bad.reason) : undefined);
  }, [agents]);

  useEffect(() => {
    void refreshCards();
    const t = setInterval(() => void refreshCards(), 20_000);
    return () => clearInterval(t);
  }, [refreshCards, dashTick]);

  const addToDashboard = useCallback(
    async (itemId: string) => {
      const t = threadsRef.current.find((x) => x.id === threadId);
      const item = t?.items.find((i) => i.id === itemId);
      const a = agents.find((x) => x.id === t?.agentId);
      if (!t || !a || !item || item.kind !== "surface") return;
      const title = item.title ?? "Card";
      await addCard(a, { cardId: cardIdFor(title, item.surfaceId), title, a2ui: item.messages, threadId: t.id }, location.origin);
      update(t.id, (x) => markOnDashboard(x, itemId));
      await refreshCards();
    },
    [agents, threadId, update, refreshCards],
  );

  const deleteCard = useCallback(
    async (c: DashCard) => {
      const a = agents.find((x) => x.id === c.agentId);
      if (!a) return;
      await removeCard(a, c.cardId, location.origin);
      await refreshCards();
    },
    [agents, refreshCards],
  );

  const busyThread = Object.entries(busy).find(([, v]) => v)?.[0];
  const refreshInbox = useCallback(async () => {
    if (!agent) return;
    try {
      let box = await fetchInbox(agent, location.origin);
      const now = Date.now();
      for (const [id, d] of decidedRef.current) {
        if (now - d.at > 60_000) decidedRef.current.delete(id);
        else box = settled(box, id, d.approve) ?? box;
      }
      setInbox(box);
      setInboxError(undefined);
      // A request that another person decided: show the decision on its card.
      for (const r of box.requests) {
        if (r.state === "pending") continue;
        // Each thread that shows the card, not only the first.
        for (const t of threadsRef.current.filter((x) => x.items.some((i) => i.kind === "approval" && i.confirmationId === r.id && !i.decision))) {
          update(t.id, (x) => decide(x, r.id, r.state === "approved" ? "approved" : "rejected", r.decidedAt ? Date.parse(r.decidedAt) : Date.now(), { decidedBy: r.decidedBy, result: r.result ?? "" }));
        }
      }
      // A request decided here or on another device: add who and the result.
      for (const r of box.requests) {
        if (r.state === "pending" || !r.result) continue;
        for (const t of threadsRef.current.filter((x) => x.items.some((i) => i.kind === "approval" && i.confirmationId === r.id && i.decision && i.result === undefined))) {
          update(t.id, (x) => ({ ...x, items: x.items.map((i) => (i.kind === "approval" && i.confirmationId === r.id ? { ...i, decidedBy: r.decidedBy, result: r.result } : i)) }));
        }
      }
    } catch (e) {
      setInboxError(e instanceof Error ? e.message : String(e));
    }
  }, [agent, update]);

  // The thread list on the server: new threads from another device, and
  // each title and pin.
  const refreshThreads = useCallback(async () => {
    if (!agent) return;
    try {
      const list = await fetchThreads(agent, location.origin);
      setThreads((local) => merge(local, list, agent.id));
    } catch {
      // An agent without the thread list keeps the browser's threads.
    }
  }, [agent]);

  // Another person signed in on this browser: the threads that it keeps are
  // not theirs. The server's list fills the sidebar again.
  useEffect(() => {
    if (!info.user || !otherUser(info.user)) return;
    setThreads([]);
    void refreshThreads();
  }, [info.user, refreshThreads]);

  useEffect(() => {
    void refreshInbox();
    void refreshThreads();
    const t = setInterval(() => {
      void refreshInbox();
      void refreshThreads();
    }, 20_000);
    return () => clearInterval(t);
  }, [refreshInbox, refreshThreads, dashTick]);

  // A thread that changed on the server (another device, or a decision in
  // Approvals) loads its history from there when it opens.
  const current = threads.find((t) => t.id === threadId);
  const needsHistory = !!current && stale(current) && !busy[current.id];
  useEffect(() => {
    if (!agent || !needsHistory || !current) return;
    const id = current.id;
    fetchHistory(agent, id, location.origin)
      .then((items) => update(id, (t) => ({ ...t, items, updatedAt: t.serverAt ?? t.updatedAt, pendingTaskId: undefined })))
      .catch(() => {});
  }, [agent, needsHistory, current, update]);

  // An open channel shows the other members' messages: its history loads
  // again every 5 seconds.
  const channelOpen = current?.kind === "channel" && route.name === "thread" ? current.id : undefined;
  useEffect(() => {
    if (!agent || !channelOpen) return;
    const t = setInterval(() => {
      if (busy[channelOpen]) return;
      fetchHistory(agent, channelOpen, location.origin)
        .then((items) => update(channelOpen, (x) => (items.length !== x.items.length ? { ...x, items, updatedAt: Date.now() } : x)))
        .catch(() => {});
    }, 5_000);
    return () => clearInterval(t);
  }, [agent, channelOpen, busy, update]);

  // The members of an open channel, with names and roles. They load again
  // when the member list changes.
  const memberKey = current?.kind === "channel" ? (current.members ?? []).join(",") : "";
  const loadMembers = useCallback(
    async (id: string) => {
      if (!agent) return;
      const people = await fetchMembers(agent, id, location.origin);
      update(id, (t) => ({ ...t, people }));
    },
    [agent, update],
  );
  useEffect(() => {
    if (channelOpen) loadMembers(channelOpen).catch(() => {});
  }, [channelOpen, memberKey, loadMembers]);

  const addToChannel = useCallback(
    async (id: string, email: string, history: boolean) => {
      if (!agent) return;
      const s = await addMember(agent, id, email, history, location.origin);
      update(id, (t) => ({ ...t, members: s.members }));
    },
    [agent, update],
  );

  const candidates = useCallback(
    async (id: string) => (agent ? fetchCandidates(agent, id, location.origin) : []),
    [agent],
  );

  const removeFromChannel = useCallback(
    async (id: string, email: string) => {
      if (!agent) return;
      await removeMember(agent, id, email, location.origin);
      update(id, (t) => ({ ...t, members: (t.members ?? []).filter((m) => m !== email) }));
    },
    [agent, update],
  );

  const renameThread = useCallback(
    async (id: string, title: string) => {
      if (!agent) return;
      const s = await patchThread(agent, id, { title }, location.origin);
      update(id, (t) => ({ ...t, title: s.title }));
    },
    [agent, update],
  );

  const setPurpose = useCallback(
    async (id: string, purpose: string) => {
      if (!agent) return;
      const s = await patchThread(agent, id, { purpose }, location.origin);
      update(id, (t) => ({ ...t, purpose: s.purpose }));
    },
    [agent, update],
  );

  // pinThread turns a chat into a channel, with its history.
  const pinThread = useCallback(
    async (id: string) => {
      if (!agent) return;
      const s = await makeChannel(agent, id, location.origin);
      setThreads((list) => merge(list, [s], agent.id));
    },
    [agent],
  );

  // decideInInbox approves or rejects a request from the Approvals page. The
  // tool runs in the thread of the person who asked.
  const decideInInbox = useCallback(
    async (id: string, approve: boolean, reason = "") => {
      if (!agent) return undefined;
      const out = await decideRequest(agent, id, approve, reason, location.origin);
      settle(id, approve);
      for (const t of threadsRef.current.filter((x) => x.items.some((i) => i.kind === "approval" && i.confirmationId === id))) {
        update(t.id, (x) => decide(x, id, approve ? "approved" : "rejected", Date.now()));
      }
      await refreshInbox();
      return out;
    },
    [agent, update, refreshInbox, settle],
  );

  return { info, single, agents: single ? (served ? [served] : []) : agents, setAgents, threads: single && served ? threads.filter((t) => t.agentId === served.id) : threads, agent, thread, threadId, route, busy: !!busy[threadId], busyThread, send, action, decideDirect, newThread: newThreadNow, selectAgent, setSelected, connect, removeAgent, cards, dashError, refreshCards, addToDashboard, deleteCard, busyMap: busy, inbox, inboxError, refreshInbox, decideInInbox, renameThread, pinThread, setPurpose, addToChannel, removeFromChannel, candidates };
}

// openApprovals gives the requests in a thread that wait for an answer.
export function openApprovals(t?: Thread): { confirmationId: string; argsHash?: string; mayApprove: boolean }[] {
  const out: { confirmationId: string; argsHash?: string; mayApprove: boolean }[] = [];
  for (const i of t?.items ?? []) {
    if (i.kind === "approval" && !i.decision) out.push({ confirmationId: i.confirmationId, argsHash: i.approval?.argsHash, mayApprove: cardView(i.messages).mayApprove });
  }
  return out;
}

// rejection is the answer that rejects one request, because the person sent a
// new message instead.
export function rejection(confirmationId: string, argsHash?: string): Part {
  return {
    data: { id: confirmationId, name: "adk_request_confirmation", response: { confirmed: false, payload: { argsHash, reason: "the person sent a new message instead" } } },
    metadata: { adk_type: "function_response" },
  };
}
