import { useState } from "react";
import type { Inbox, Request } from "../lib/approvals";
import { threadTitle } from "../lib/approvals";
import { ago } from "../lib/look";
import type { Thread } from "../lib/thread";
import { IconMenu, IconShield } from "./icons";

// Approvals lists the requests that wait for this person, and the ones they
// asked for, from every thread.
export function Approvals({ inbox, error, threads, now, onDecide, onMenu }: {
  inbox?: Inbox;
  error?: string;
  threads: Thread[];
  now: number;
  onDecide: (id: string, approve: boolean) => Promise<{ reply?: string } | undefined>;
  onMenu: () => void;
}) {
  const requests = inbox?.requests ?? [];
  const forMe = requests.filter((r) => r.state === "pending" && r.mayApprove);
  const mineWaiting = requests.filter((r) => r.state === "pending" && !r.mayApprove && r.mine);
  const decided = requests.filter((r) => r.state !== "pending");
  return (
    <main className="main">
      <header className="dash-head">
        <div className="dash-title-row">
          <button type="button" className="icon-btn menu-btn" aria-label="Open the sidebar" onClick={onMenu}><IconMenu /></button>
          <h1>Approvals</h1>
          <span className="meta">{forMe.length === 0 ? "Nothing waits for you" : `${forMe.length} wait${forMe.length === 1 ? "s" : ""} for you`}</span>
        </div>
      </header>
      <div className="inbox">
        {error && <div className="error-line">{error}</div>}
        <Section title="Waiting for you" empty="No request waits for you.">
          {forMe.map((r) => <Row key={r.id} r={r} threads={threads} now={now} onDecide={onDecide} />)}
        </Section>
        {mineWaiting.length > 0 && (
          <Section title="You asked, waiting for someone else">
            {mineWaiting.map((r) => <Row key={r.id} r={r} threads={threads} now={now} onDecide={onDecide} />)}
          </Section>
        )}
        {decided.length > 0 && (
          <Section title="Decided in the last 7 days">
            {decided.map((r) => <Row key={r.id} r={r} threads={threads} now={now} onDecide={onDecide} />)}
          </Section>
        )}
      </div>
    </main>
  );
}

function Section({ title, empty, children }: { title: string; empty?: string; children: React.ReactNode }) {
  const has = Array.isArray(children) ? children.length > 0 : Boolean(children);
  return (
    <section className="inbox-section" aria-label={title}>
      <h2 className="side-label">{title}</h2>
      {has ? children : empty && <div className="empty-note">{empty}</div>}
    </section>
  );
}

const stateText: Record<Request["state"], string> = { pending: "Waits", approved: "Approved", rejected: "Rejected", expired: "Expired" };

function Row({ r, threads, now, onDecide }: { r: Request; threads: Thread[]; now: number; onDecide: (id: string, approve: boolean) => Promise<{ reply?: string } | undefined> }) {
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string>();
  const [reply, setReply] = useState<string>();
  const where = threadTitle(threads, r.threadId);
  const act = async (approve: boolean) => {
    setBusy(true);
    setErr(undefined);
    try {
      const out = await onDecide(r.id, approve);
      setReply(out?.reply);
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <article className="approval inbox-row" aria-label={r.title ?? r.summary}>
      <div className="approval-head">
        <IconShield />
        <span className="t">{r.title ?? `Approval: ${r.tool}`}</span>
        <span className={`decision ${r.state}`}>{stateText[r.state]}{r.decidedBy && r.decidedBy !== "kit" ? ` · ${r.decidedBy}` : ""}</span>
      </div>
      <div className="meta">
        Asked by {r.askedBy || "you"} · {ago(Date.parse(r.createdAt), now)}
        {where ? <> · <a href={`#/t/${r.threadId}`}>{where}</a></> : null}
        {r.state === "pending" && r.waitsFor && !r.mayApprove ? ` · waits for ${r.waitsFor}` : ""}
      </div>
      {r.state === "pending" && r.mayApprove && <p className="msg-text question">Does this look right?</p>}
      <p className="msg-text">{r.summary}</p>
      {r.result && r.state !== "pending" && <p className="msg-text meta">Result: {r.result}</p>}
      {r.reason && <p className="msg-text meta">Reason: {r.reason}</p>}
      {reply && <p className="msg-text">{reply}</p>}
      {err && <div className="error-line">{err}</div>}
      {r.state === "pending" && (
        <div className="btn-row">
          {r.mayApprove && <button type="button" className="btn primary" disabled={busy} onClick={() => void act(true)}>Approve</button>}
          <button type="button" className="btn" disabled={busy} onClick={() => void act(false)}>{r.mayApprove ? "Reject" : "Withdraw"}</button>
        </div>
      )}
    </article>
  );
}
