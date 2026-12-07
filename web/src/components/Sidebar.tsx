import { useState } from "react";
import { forgetThreads, type Agent } from "../lib/storage";
import type { Thread } from "../lib/thread";
import type { Info } from "../lib/people";
import { agentColor, ago, initial } from "../lib/look";
import { IconBoard, IconLogo, IconPlus, IconShield } from "./icons";

export function Sidebar({ agents, threads, agentId, threadId, route, busyThread, dashboardMeta, now, waiting = 0, waitingThreads, info, onAgent, onThread, onNewThread, onNewChannel }: {
  agents: Agent[];
  threads: Thread[];
  agentId?: string;
  threadId?: string;
  route: string;
  busyThread?: string;
  dashboardMeta: string;
  now: number;
  waiting?: number;
  waitingThreads?: Set<string>;
  info?: Info;
  onAgent: (id: string) => void;
  onThread: (id: string) => void;
  onNewThread: () => void;
  onNewChannel?: (title: string, purpose: string) => Promise<void>;
}) {
  const agent = agents.find((a) => a.id === agentId);
  const all = threads.filter((t) => t.agentId === agentId).sort((a, b) => Math.max(b.updatedAt, b.serverAt ?? 0) - Math.max(a.updatedAt, a.serverAt ?? 0));
  const channels = all.filter((t) => t.kind === "channel");
  const chats = all.filter((t) => t.kind !== "channel");
  const pinned = chats.filter((t) => t.pinned);
  const mine = chats.filter((t) => !t.pinned);
  const [making, setMaking] = useState(false);
  const [name, setName] = useState("");
  const [purpose, setPurpose] = useState("");
  const [err, setErr] = useState<string>();
  const single = info?.console?.singleAgent === true;
  return (
    <aside className="sidebar">
      <div className="brand">
        <span className="brand-mark" aria-hidden="true"><IconLogo /></span>
        {single && agent ? agent.name : "Agent Console"}
      </div>

      <a href="#/dashboard" className="dash-link" aria-current={route === "dashboard" ? "page" : undefined}>
        <span className="icon-tile"><IconBoard /></span>
        <span className="stack">
          <span className="title-sm">Dashboard</span>
          <span className="meta">{dashboardMeta}</span>
        </span>
      </a>

      <a href="#/approvals" className="dash-link" aria-current={route === "approvals" ? "page" : undefined}>
        <span className="icon-tile"><IconShield /></span>
        <span className="stack">
          <span className="title-sm">Approvals</span>
          <span className="meta">{waiting === 0 ? "Nothing waits for you" : `${waiting} wait${waiting === 1 ? "s" : ""} for you`}</span>
        </span>
        {waiting > 0 && <span className="count-badge" aria-label={`${waiting} requests wait for you`}>{waiting}</span>}
      </a>

      {!single && <nav aria-label="Agents" className="stack" style={{ gap: 2 }}>
        <div className="side-label">Agents</div>
        {agents.length === 0 && <div className="empty-note">No agent yet. Connect one below.</div>}
        {agents.map((a) => (
          <button key={a.id} type="button" className="row-btn" aria-current={a.id === agentId && route === "thread"} onClick={() => onAgent(a.id)}>
            <span className="avatar" style={{ background: agentColor(a.id) }}>
              {initial(a.name)}
              <span className="dot" style={{ background: threads.some((t) => t.id === busyThread && t.agentId === a.id) ? "#F0616D" : "#4CC38A" }} />
            </span>
            <span className="stack">
              <span className="title-sm">{a.name}</span>
              <span className="meta">{threads.some((t) => t.id === busyThread && t.agentId === a.id) ? "Working" : a.description || "Idle"}</span>
            </span>
          </button>
        ))}
      </nav>}

      {agent && onNewChannel && (
        <nav aria-label="Channels" className="stack" style={{ gap: 2 }}>
          <div className="side-label">
            <span>Channels</span>
            <button type="button" className="icon-btn" aria-label="New channel" onClick={() => { setMaking(!making); setErr(undefined); }}><IconPlus /></button>
          </div>
          {making && (
            <form className="new-channel" onSubmit={(e) => {
              e.preventDefault();
              const n = name.trim();
              if (!n) return;
              onNewChannel(n, purpose.trim()).then(() => { setMaking(false); setName(""); setPurpose(""); }, (x: unknown) => setErr(x instanceof Error ? x.message : String(x)));
            }}>
              <label htmlFor="channel-name" className="sr-only">Channel name</label>
              <input id="channel-name" placeholder="new-beers" value={name} autoFocus onChange={(e) => setName(e.target.value)} />
              <label htmlFor="channel-purpose" className="sr-only">What the channel is for</label>
              <textarea id="channel-purpose" rows={3} maxLength={500} placeholder="What is it for? For example: add a new beer to Shopify and the POS." value={purpose} onChange={(e) => setPurpose(e.target.value)} />
              <button type="submit" className="btn primary">Make</button>
              {err && <div className="error-line">{err}</div>}
            </form>
          )}
          {channels.length === 0 && !making && <div className="empty-note">No channels yet.</div>}
          {channels.map((t) => (
            <button key={t.id} type="button" className="row-btn thread-row" title={t.purpose} aria-current={t.id === threadId && route === "thread"} onClick={() => onThread(t.id)}>
              <span className="stack" style={{ flex: 1, gap: 2 }}>
                <span className="meta" style={{ color: "var(--text)", fontSize: 13 }}># {t.title}</span>
                <span className="meta" style={{ color: "var(--faint)" }}>{t.members?.length ?? 0} member{(t.members?.length ?? 0) === 1 ? "" : "s"} · {ago(Math.max(t.updatedAt, t.serverAt ?? 0), now)}</span>
              </span>
              {waitingThreads?.has(t.id) && <span className="wait-dot" aria-label="A request waits for you" />}
              {t.id === busyThread && <span className="live-tag">LIVE</span>}
            </button>
          ))}
        </nav>
      )}

      {agent && (
        <nav aria-label={`Chats with ${agent.name}`} className="stack" style={{ gap: 2, minHeight: 0 }}>
          <div className="side-label">
            <span>{single ? "Chats" : `Chats · ${agent.name}`}</span>
            <button type="button" className="icon-btn" aria-label="New chat" onClick={onNewThread}><IconPlus /></button>
          </div>
          {pinned.length > 0 && <div className="side-label">Pinned</div>}
          {pinned.map((t) => (
            <button key={t.id} type="button" className="row-btn thread-row" aria-current={t.id === threadId && route === "thread"} onClick={() => onThread(t.id)}>
              <span className="stack" style={{ flex: 1, gap: 2 }}>
                <span className="meta" style={{ color: "var(--text)", fontSize: 13 }}>{t.title}</span>
              </span>
              {waitingThreads?.has(t.id) && <span className="wait-dot" aria-label="A request waits for you" />}
            </button>
          ))}
          {pinned.length > 0 && mine.length > 0 && <div className="side-label">Recent</div>}
          {mine.length === 0 && pinned.length === 0 && <div className="empty-note">No chats yet.</div>}
          {mine.map((t) => (
            <button key={t.id} type="button" className="row-btn thread-row" aria-current={t.id === threadId && route === "thread"} onClick={() => onThread(t.id)}>
              <span className="stack" style={{ flex: 1, gap: 2 }}>
                <span className="meta" style={{ color: "var(--text)", fontSize: 13 }}>{t.title}</span>
                <span className="meta" style={{ color: "var(--faint)" }}>{ago(Math.max(t.updatedAt, t.serverAt ?? 0), now)}{waitingThreads?.has(t.id) ? " · waits for you" : ""}</span>
              </span>
              {waitingThreads?.has(t.id) && <span className="wait-dot" aria-label="A request waits for you" />}
              {t.id === busyThread && <span className="live-tag">LIVE</span>}
            </button>
          ))}
        </nav>
      )}

      <div className="side-foot">
        {info?.admin && <a href="#/people" className="connect-link" aria-current={route === "people" ? "page" : undefined}>People</a>}
        {!single && <a href="#/connect" className="connect-link"><IconPlus /> Connect an agent</a>}
        {info?.user && (
          <div className="side-user">
            <span>{info.user}{info.role ? ` · ${info.role}` : ""}</span>
            {info.signOut && <a href={info.signOut} onClick={() => forgetThreads()}>Sign out</a>}
          </div>
        )}
      </div>
    </aside>
  );
}
