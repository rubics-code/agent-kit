import { useCallback, useEffect, useRef, useState } from "react";
import type { ActionPayload } from "@a2ui/web_core";
import type { Agent } from "../lib/storage";
import type { Item, Thread } from "../lib/thread";
import { agentColor, clock, initial, toolLabel } from "../lib/look";
import { A2uiBlock } from "./A2uiBlock";
import { Approval } from "./Approval";
import { IconMenu, IconMic } from "./icons";
import { Recorder, transcribe } from "../lib/voice";
import { Markdown } from "../lib/markdown";
import { displayName, shortName } from "../lib/serverThreads";
import { Members } from "./Members";

export type ThreadActions = {
  send: (text: string, voice?: boolean) => void;
  addToDashboard: (itemId: string) => Promise<void>;
  action: (a: ActionPayload) => void;
  decide: (confirmationId: string, approve: boolean) => void;
  // view says, from Approvals, whether this person may approve a request.
  view?: (confirmationId: string) => { mayApprove: boolean; waitsFor?: string; mine: boolean } | undefined;
  me?: string;
  addMember?: (email: string, history: boolean) => Promise<void>;
  candidates?: () => Promise<import("../lib/serverThreads").Candidate[]>;
  removeMember?: (email: string) => Promise<void>;
};

export function ThreadView({ agent, thread, busy, onMenu, actions, onRename, onPin, onPurpose }: {
  agent: Agent;
  thread?: Thread;
  busy: boolean;
  onMenu: () => void;
  actions: ThreadActions;
  onRename?: (title: string) => Promise<void>;
  onPin?: () => Promise<void>; // a chat becomes a channel
  onPurpose?: (purpose: string) => Promise<void>;
}) {
  const [renaming, setRenaming] = useState(false);
  const [title, setTitle] = useState("");
  const [err, setErr] = useState<string>();
  const [showMembers, setShowMembers] = useState<false | "list" | "add">(false);
  const [editing, setEditing] = useState(false);
  const [purpose, setPurpose] = useState("");
  const end = useRef<HTMLDivElement>(null);
  useEffect(() => { end.current?.scrollIntoView({ block: "end" }); }, [thread?.items.length, thread?.streaming]);
  const color = agentColor(agent.id);
  const items = thread?.items ?? [];
  const nameOf = (email: string) => {
    const p = thread?.people?.find((m) => m.email === email);
    return p ? displayName(p) : shortName(email);
  };
  const memberCount = thread?.members?.length ?? 0;

  return (
    <main className="main">
      <header className="topbar">
        <button type="button" className="icon-btn menu-btn" aria-label="Open the sidebar" onClick={onMenu}><IconMenu /></button>
        <span className="agent-orb">
          {busy && <span className="ring" />}
          <span className="core" style={{ background: color }}>{initial(agent.name)}</span>
        </span>
        <div className="stack" style={{ flex: 1, minWidth: 0 }}>
          {renaming ? (
            <form className="rename" onSubmit={(e) => {
              e.preventDefault();
              const t = title.trim();
              if (!t || !onRename) return;
              onRename(t).then(() => setRenaming(false), (x: unknown) => setErr(x instanceof Error ? x.message : String(x)));
            }}>
              <label htmlFor="thread-title" className="sr-only">Thread name</label>
              <input id="thread-title" value={title} autoFocus onChange={(e) => setTitle(e.target.value)} />
              <button type="submit" className="btn primary">Save</button>
              <button type="button" className="btn" onClick={() => setRenaming(false)}>Cancel</button>
            </form>
          ) : (
            <span className="top-title">{thread?.title ?? "New thread"}</span>
          )}
          <span className="meta">{err ?? (thread?.kind === "channel" ? `Channel · ${(thread.members ?? []).map(nameOf).join(", ")} and ${agent.name}` : `${agent.name}${agent.description ? ` · ${agent.description}` : ""}`)}</span>
          {thread?.kind === "channel" && thread.purpose && !editing && (
            <span className="meta channel-purpose">
              {thread.purpose}
              {onPurpose && <button type="button" className="link-btn" onClick={() => { setPurpose(thread.purpose ?? ""); setEditing(true); setErr(undefined); }}>Edit</button>}
            </span>
          )}
        </div>
        {thread && (thread.items.length > 0 || thread.kind === "channel") && !renaming && !editing && onRename && (
          <div className="thread-actions">
            {thread.kind === "channel" && actions.addMember && <button type="button" className="btn" aria-expanded={showMembers === "add"} onClick={() => { setShowMembers(showMembers === "add" ? false : "add"); setErr(undefined); }}>Add people</button>}
            {thread.kind === "channel" && <button type="button" className="btn" aria-expanded={showMembers === "list"} onClick={() => { setShowMembers(showMembers === "list" ? false : "list"); setErr(undefined); }}>Members · {memberCount}</button>}
            <button type="button" className="btn" onClick={() => { setTitle(thread.title); setRenaming(true); setErr(undefined); }}>Rename</button>
            {thread.kind !== "channel" && onPin && (
              <button type="button" className="btn" title="Make this chat a channel, so you can add people from the team"
                onClick={() => { onPin().then(() => setShowMembers("add"), (x: unknown) => setErr(x instanceof Error ? x.message : String(x))); }}>Pin as channel</button>
            )}
          </div>
        )}
      </header>
      {showMembers && thread?.kind === "channel" && (
        <Members
          members={thread.people ?? (thread.members ?? []).map((email) => ({ email }))}
          me={actions.me}
          agentName={agent.name}
          adding={showMembers === "add"}
          candidates={actions.candidates}
          onAdd={actions.addMember}
          onRemove={actions.removeMember}
          onClose={() => setShowMembers(false)}
        />
      )}
        {editing && (
          <form className="purpose-form" onSubmit={(e) => {
            e.preventDefault();
            if (!onPurpose) return;
            onPurpose(purpose.trim()).then(() => setEditing(false), (x: unknown) => setErr(x instanceof Error ? x.message : String(x)));
          }}>
            <label htmlFor="channel-purpose-edit" className="sr-only">What the channel is for</label>
            <textarea id="channel-purpose-edit" rows={3} maxLength={500} placeholder="What is the channel for? Each night, the agent reads the channel and keeps this up to date." value={purpose} autoFocus onChange={(e) => setPurpose(e.target.value)} />
            <button type="submit" className="btn primary">Save</button>
            <button type="button" className="btn" onClick={() => setEditing(false)}>Cancel</button>
          </form>
        )}

      <div className="scroll">
        <div className="column" aria-live="polite">
          {items.length === 0 && !busy && (thread?.kind === "channel" ? (
            <div className="blank">
              <div className="channel-intro">
                <strong># {thread.title}</strong>
                {thread.purpose && <p>{thread.purpose}</p>}
                <p>Ask {agent.name} something to start the channel.</p>
              </div>
            </div>
          ) : <div className="blank">Ask {agent.name} something to start the thread.</div>)}
          {thread?.seesFrom && <div className="day">You joined on {new Date(thread.seesFrom).toLocaleDateString(undefined, { day: "numeric", month: "short" })}. The messages from before then are not shown.</div>}
          {items.length > 0 && <div className="day">{new Date(items[0]!.at).toLocaleDateString(undefined, { weekday: "long", day: "numeric", month: "short" })}, {clock(items[0]!.at)}</div>}
          {group(items).map((g, i) =>
            g.who === "user" ? (
              <UserMsg key={i} items={g.items} me={actions.me} nameOf={nameOf} />
            ) : (
              <AgentMsg key={i} agent={agent} color={color} items={g.items} busy={busy} actions={actions} />
            ),
          )}
          {thread?.streaming && (
            <div className="msg">
              <span className="avatar sm" style={{ background: color }}>{initial(agent.name)}</span>
              <div className="msg-body msg-text"><Markdown text={thread.streaming} /></div>
            </div>
          )}
          {busy && !thread?.streaming && (
            <div className="working">
              <span className="avatar sm" style={{ background: color }}>{initial(agent.name)}</span>
              <span className="bars" aria-hidden="true"><span /><span /><span /></span>
              <span>{agent.name} is working{runningTool(items)}</span>
            </div>
          )}
          <div ref={end} />
        </div>
      </div>

      <Composer agent={agent} busy={busy} onSend={actions.send} />
    </main>
  );
}

function runningTool(items: Item[]): string {
  const t = items.findLast((i) => i.kind === "tool" && i.state === "running");
  return t && t.kind === "tool" ? ` · ${t.name}` : "";
}

type Group = { who: "user" | "agent"; items: Item[] };
function group(items: Item[]): Group[] {
  const out: Group[] = [];
  for (const it of items) {
    const who = it.kind === "user" ? "user" : "agent";
    const last = out.at(-1);
    if (last && last.who === who && who === "agent") last.items.push(it);
    else out.push({ who, items: [it] });
  }
  return out;
}

function UserMsg({ items, me, nameOf }: { items: Item[]; me?: string; nameOf: (email: string) => string }) {
  const it = items[0]!;
  if (it.kind !== "user") return null;
  const name = !it.author || it.author === me ? "You" : nameOf(it.author);
  return (
    <div className="msg">
      <span className="avatar sm" style={{ background: name === "You" ? "#F2A65A" : agentColor(it.author ?? ""), color: "#1A1206" }}>{name.charAt(0)}</span>
      <div className="msg-body">
        <div className="msg-head"><b>{name}</b> <span>· {it.voice ? "voice" : "typed"} · {clock(it.at)}</span></div>
        <p className="msg-text">{it.text}</p>
      </div>
    </div>
  );
}

function AgentMsg({ agent, color, items, busy, actions }: { agent: Agent; color: string; items: Item[]; busy: boolean; actions: ThreadActions }) {
  const tools = items.filter((i) => i.kind === "tool");
  return (
    <div className="msg">
      <span className="avatar sm" style={{ background: color }}>{initial(agent.name)}</span>
      <div className="msg-body">
        <div className="msg-head"><b>{agent.name}</b> <span>· {clock(items[0]!.at)}</span></div>
        {tools.length > 0 && (
          <div className="chips">
            {tools.map((t) => t.kind === "tool" && <span key={t.id} className={`chip ${t.state}`}>{toolLabel(t.name, t.state, t.ms)}</span>)}
          </div>
        )}
        {items.map((it) => {
          switch (it.kind) {
            case "agent":
              return <div key={it.id} className="msg-text"><Markdown text={it.text} /></div>;
            case "error":
              return <p key={it.id} className="error-line" role="alert">{it.text}</p>;
            case "surface":
              return it.title ? (
                <ToolCard key={it.id} item={it} onAdd={() => actions.addToDashboard(it.id)} />
              ) : (
                <A2uiBlock key={it.id} messages={it.messages} onAction={busy ? undefined : actions.action} />
              );
            case "approval":
              return <Approval key={it.id} item={it} busy={busy} view={actions.view?.(it.confirmationId)} onAction={actions.action} onDecide={(ok) => actions.decide(it.confirmationId, ok)} />;
            default:
              return null;
          }
        })}
      </div>
    </div>
  );
}

function ToolCard({ item, onAdd }: { item: Extract<Item, { kind: "surface" }>; onAdd: () => Promise<void> }) {
  const [state, setState] = useState<"idle" | "busy" | "error">("idle");
  return (
    <section className="tool-card" aria-label={item.title}>
      <div className="tool-card-head">
        <span className="kit-card-title">{item.title}</span>
        {item.onDashboard ? (
          <span className="ok-line">On the dashboard</span>
        ) : (
          <button
            type="button"
            className="btn small"
            disabled={state === "busy"}
            onClick={() => {
              setState("busy");
              onAdd().then(() => setState("idle"), () => setState("error"));
            }}
          >
            Add to dashboard
          </button>
        )}
      </div>
      {state === "error" && <div className="error-line" role="alert">The agent did not keep the card.</div>}
      <div className="tool-card-body"><A2uiBlock messages={item.messages} /></div>
    </section>
  );
}

function Composer({ agent, busy, onSend }: { agent: Agent; busy: boolean; onSend: (t: string, voice?: boolean) => void }) {
  const [text, setText] = useState("");
  const voice = useHoldToTalk(agent, (said) => onSend(said, true));
  const touch = useCoarsePointer();
  const submit = () => {
    const t = text.trim();
    if (!t || busy) return;
    onSend(t);
    setText("");
  };
  const holdKeys = {
    onKeyDown: (e: React.KeyboardEvent) => {
      if ((e.key === " " || e.key === "Enter") && !e.repeat && e.currentTarget.tagName === "BUTTON") {
        e.preventDefault();
        void voice.start();
      }
      if (e.key === "Escape") void voice.stop(true);
    },
    onKeyUp: (e: React.KeyboardEvent) => {
      if ((e.key === " " || e.key === "Enter") && e.currentTarget.tagName === "BUTTON") void voice.stop();
    },
  };
  return (
    <div className="composer-wrap">
      <div className="composer-col">
        {voice.state === "recording" ? (
          <div className="composer recording" role="status" aria-label="Recording">
            <span className="rec-dot" aria-hidden="true" />
            <span className="mono rec-time">{voice.clock}</span>
            <span className="bars" aria-hidden="true"><span /><span /><span /><span /><span /><span /></span>
            <span className="rec-hint">Listening…</span>
            <button
              type="button"
              className="talk-btn"
              onPointerUp={() => void voice.stop()}
              onPointerCancel={() => void voice.stop(true)}
              onPointerLeave={(e) => e.buttons && void voice.stop()}
              onContextMenu={(e) => e.preventDefault()}
              onKeyUp={holdKeys.onKeyUp}
              onKeyDown={holdKeys.onKeyDown}
              autoFocus
            >
              Release to send
            </button>
          </div>
        ) : (
          <form className="composer" onSubmit={(e) => { e.preventDefault(); submit(); }}>
            <label htmlFor="msg" className="sr-only">Message {agent.name}</label>
            <input
              id="msg"
              value={text}
              onChange={(e) => setText(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === " " && !text && !e.repeat) {
                  e.preventDefault();
                  void voice.start();
                }
              }}
              onKeyUp={(e) => e.key === " " && !text && void voice.stop()}
              placeholder={voice.state === "working" ? "Turning your words into text…" : touch ? `Message ${agent.name}` : `Type to ${agent.name}, or hold Space to talk`}
              autoComplete="off"
              disabled={voice.state === "working"}
            />
            {text.trim() ? (
              <button type="submit" className="send-btn" disabled={busy}>Send</button>
            ) : (
              <button
                type="button"
                className="talk-btn"
                aria-label={`Hold to talk to ${agent.name}`}
                disabled={voice.state === "working"}
                onPointerDown={(e) => { e.preventDefault(); void voice.start(); }}
                onPointerUp={() => void voice.stop()}
                onPointerCancel={() => void voice.stop(true)}
                onContextMenu={(e) => e.preventDefault()}
                onKeyDown={holdKeys.onKeyDown}
                onKeyUp={holdKeys.onKeyUp}
              >
                <IconMic /> Hold to talk
              </button>
            )}
          </form>
        )}
        {voice.error && <div className="error-line" role="alert">{voice.error}</div>}
        <div className="hints">
          <span><b>Space</b> hold to talk</span>
          <span><b>Enter</b> send text</span>
          <span><b>Esc</b> cancel</span>
          <span style={{ flex: 1 }} />
          <span>Keys stay on the agent. This page holds none.</span>
        </div>
      </div>
    </div>
  );
}

// useHoldToTalk records while a person holds, then sends the audio to the
// agent for text.
function useHoldToTalk(agent: Agent, onText: (t: string) => void) {
  const rec = useRef<{ r: Recorder; ready: Promise<boolean>; isReady: boolean } | undefined>(undefined);
  const started = useRef(0);
  const [state, setState] = useState<"idle" | "recording" | "working">("idle");
  const [error, setError] = useState<string>();
  const [now, setNow] = useState(0);

  useEffect(() => {
    if (state !== "recording") return;
    const t = setInterval(() => setNow(Date.now()), 250);
    return () => clearInterval(t);
  }, [state]);

  const start = useCallback(async () => {
    if (rec.current) return;
    setError(undefined);
    const r = new Recorder();
    started.current = Date.now();
    const cur = { r, ready: Promise.resolve(false), isReady: false };
    cur.ready = r.start().then(
      () => (cur.isReady = true),
      () => false,
    );
    rec.current = cur;
    const ready = cur.ready;
    if (await ready) {
      if (rec.current?.r === r) {
        setNow(Date.now());
        setState("recording");
      }
    } else {
      if (rec.current?.r === r) rec.current = undefined;
      setError("The browser did not give the microphone. Allow it for this page, then try again.");
    }
  }, []);

  const stop = useCallback(
    async (cancel = false) => {
      const cur = rec.current;
      if (!cur) return;
      rec.current = undefined;
      const early = !cur.isReady;
      const short = Date.now() - started.current < 400;
      if (!(await cur.ready)) return;
      if (early && !cancel) {
        await cur.r.stop(true);
        setState("idle");
        setError("The microphone is ready now. Hold the button while you talk.");
        return;
      }
      const blob = await cur.r.stop(cancel || short);
      if (!blob) {
        setState("idle");
        if (short && !cancel) setError("Hold the button while you talk.");
        return;
      }
      setState("working");
      try {
        const said = await transcribe(agent, blob);
        if (said) onText(said);
        else setError("No speech was heard.");
      } catch (e) {
        setError(e instanceof Error ? e.message : String(e));
      } finally {
        setState("idle");
      }
    },
    [agent, onText],
  );

  const secs = Math.max(0, Math.floor((now - started.current) / 1000));
  return { state, error, start, stop, clock: `${Math.floor(secs / 60)}:${String(secs % 60).padStart(2, "0")}` };
}

// useCoarsePointer is true on a touch screen, where there is no Space key to hold.
function useCoarsePointer(): boolean {
  const query = "(pointer: coarse)";
  const [coarse, setCoarse] = useState(() => typeof matchMedia === "function" && matchMedia(query).matches);
  useEffect(() => {
    if (typeof matchMedia !== "function") return;
    const m = matchMedia(query);
    const on = () => setCoarse(m.matches);
    m.addEventListener("change", on);
    return () => m.removeEventListener("change", on);
  }, []);
  return coarse;
}
