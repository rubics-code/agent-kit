import { useState } from "react";
import type { Member } from "../lib/serverThreads";
import { displayName, toolWords } from "../lib/serverThreads";
import { agentColor } from "../lib/look";

// Members is the panel of a channel's members: each person with the name,
// the role and the requests that they approve, then the agent.
export function Members({ members, me, agentName, onAdd, onRemove, onClose }: {
  members: Member[];
  me?: string;
  agentName: string;
  onAdd?: (email: string) => Promise<void>;
  onRemove?: (email: string) => Promise<void>;
  onClose: () => void;
}) {
  const [email, setEmail] = useState("");
  const [err, setErr] = useState<string>();
  const [busy, setBusy] = useState(false);
  const act = (f: () => Promise<void>) => {
    setBusy(true);
    setErr(undefined);
    f().catch((x: unknown) => setErr(x instanceof Error ? x.message : String(x))).finally(() => setBusy(false));
  };

  return (
    <section className="members-panel" aria-label="Members of the channel">
      <div className="members-head">
        <h2 className="side-label">Members · {members.length}</h2>
        <button type="button" className="btn" onClick={onClose}>Close</button>
      </div>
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
      {onAdd && (
        <form className="rename" onSubmit={(e) => {
          e.preventDefault();
          const v = email.trim();
          if (!v) return;
          act(async () => { await onAdd(v); setEmail(""); });
        }}>
          <label htmlFor="member-email" className="sr-only">Email of the person to add</label>
          <input id="member-email" type="email" placeholder="name@example.com" value={email} onChange={(e) => setEmail(e.target.value)} />
          <button type="submit" className="btn primary" disabled={busy}>Add</button>
        </form>
      )}
      {err && <div className="error-line">{err}</div>}
    </section>
  );
}

function approvesText(m: Member): string {
  if (m.approvesAll) return "Approves each request.";
  if (!m.approves?.length) return "Approves only their own requests that need no other person.";
  return `Approves: ${m.approves.map(toolWords).join(", ")}.`;
}
