import { useEffect, useRef, useState } from "react";
import type { Candidate, Member } from "../lib/serverThreads";
import { displayName, toolWords } from "../lib/serverThreads";
import { agentColor } from "../lib/look";

// Members is the panel of a channel's members: each person with the name,
// the role and the requests that they approve, then the agent. Below them,
// a member adds people from the agent's users.
export function Members({ members, me, agentName, adding, candidates, onAdd, onRemove, onClose }: {
  members: Member[];
  me?: string;
  agentName: string;
  adding?: boolean; // open with the list of people to add
  candidates?: () => Promise<Candidate[]>;
  onAdd?: (email: string, history: boolean) => Promise<void>;
  onRemove?: (email: string) => Promise<void>;
  onClose: () => void;
}) {
  const [err, setErr] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [people, setPeople] = useState<Candidate[]>();
  const [picked, setPicked] = useState<Set<string>>(new Set());
  const [history, setHistory] = useState(true);
  const memberKey = members.map((m) => m.email).join(",");
  // The function is new on each render; the list loads again only when the
  // members change.
  const load = useRef(candidates);
  load.current = candidates;
  const canAdd = !!candidates;

  useEffect(() => {
    if (!load.current) return;
    let live = true;
    load.current().then((p) => live && setPeople(p), (x: unknown) => live && setErr(x instanceof Error ? x.message : String(x)));
    return () => { live = false; };
  }, [canAdd, memberKey]);

  const act = (f: () => Promise<void>) => {
    setBusy(true);
    setErr(undefined);
    f().catch((x: unknown) => setErr(x instanceof Error ? x.message : String(x))).finally(() => setBusy(false));
  };
  const toggle = (email: string) => setPicked((s) => {
    const n = new Set(s);
    if (n.has(email)) n.delete(email); else n.add(email);
    return n;
  });

  const addForm = onAdd && candidates && (
    <form className="add-people" aria-label="Add people" onSubmit={(e) => {
      e.preventDefault();
      if (picked.size === 0) return;
      act(async () => {
        for (const email of picked) await onAdd(email, history);
        setPicked(new Set());
      });
    }}>
      <h3 className="side-label">Add people</h3>
      {people === undefined && !err && <div className="meta">Loading the people…</div>}
      {people?.length === 0 && <div className="meta">Each user of {agentName} is in the channel. An admin adds new users on the People page.</div>}
      {people && people.length > 0 && (
        <>
          <ul className="members-list">
            {people.map((p) => (
              <li key={p.email} className="member-row">
                <label className="pick">
                  <input type="checkbox" checked={picked.has(p.email)} onChange={() => toggle(p.email)} />
                  <span className="avatar sm" style={{ background: agentColor(p.email), color: "#1A1206" }}>{displayName(p).charAt(0)}</span>
                  <span className="stack" style={{ flex: 1, minWidth: 0, gap: 2 }}>
                    <span><b>{displayName(p)}</b>{p.role && <span className="role-tag">{p.role}</span>}</span>
                    <span className="meta">{p.email}</span>
                  </span>
                </label>
              </li>
            ))}
          </ul>
          <fieldset className="history-choice">
            <legend className="meta">What do they see?</legend>
            <label><input type="radio" name="history" checked={history} onChange={() => setHistory(true)} /> The earlier messages too</label>
            <label><input type="radio" name="history" checked={!history} onChange={() => setHistory(false)} /> Only the new messages</label>
            {!history && <p className="meta">{agentName} still knows the earlier messages. It does not repeat them to these people unless a member asks.</p>}
          </fieldset>
          <button type="submit" className="btn primary" disabled={busy || picked.size === 0}>
            {picked.size > 1 ? `Add ${picked.size} people` : "Add"}
          </button>
        </>
      )}
    </form>
  );

  return (
    <section className="members-panel" aria-label="Members of the channel">
      <div className="members-head">
        <h2 className="side-label">Members · {members.length}</h2>
        <button type="button" className="btn" onClick={onClose}>Close</button>
      </div>
      {adding && addForm}
      <ul className="members-list">
        {members.map((m) => (
          <li key={m.email} className="member-row">
            <span className="avatar sm" style={{ background: agentColor(m.email), color: "#1A1206" }}>{displayName(m).charAt(0)}</span>
            <span className="stack" style={{ flex: 1, minWidth: 0, gap: 2 }}>
              <span><b>{displayName(m)}</b>{m.email === me ? " (you)" : ""}{m.role && <span className="role-tag">{m.role}</span>}</span>
              <span className="meta">{m.email}</span>
              <span className="meta">{approvesText(m)}</span>
            </span>
            {onRemove && members.length > 1 && (
              <button type="button" className="btn" disabled={busy} aria-label={`Remove ${m.email} from the channel`}
                onClick={() => { if (confirm(`Remove ${m.email} from the channel?`)) act(() => onRemove(m.email)); }}>Remove</button>
            )}
          </li>
        ))}
        <li className="member-row">
          <span className="avatar sm" style={{ background: "var(--raised)" }}>{agentName.charAt(0)}</span>
          <span className="stack" style={{ flex: 1, gap: 2 }}>
            <span><b>{agentName}</b><span className="role-tag">agent</span></span>
            <span className="meta">Answers each person with the tools of their role.</span>
          </span>
        </li>
      </ul>
      {!adding && addForm}
      {err && <div className="error-line">{err}</div>}
    </section>
  );
}

function approvesText(m: Member): string {
  if (m.approvesAll) return "Approves each request.";
  if (!m.approves?.length) return "Approves only their own requests that need no other person.";
  return `Approves: ${m.approves.map(toolWords).join(", ")}.`;
}
