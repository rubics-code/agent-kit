import { useEffect, useState } from "react";
import { Connect } from "./components/Connect";
import { Dashboard } from "./components/Dashboard";
import { Approvals } from "./components/Approvals";
import { People } from "./components/People";
import { PasskeyAlert } from "./components/PasskeyAlert";
import { ago } from "./lib/look";
import { lastChange } from "./lib/dashboard";
import { Sidebar } from "./components/Sidebar";
import { ThreadView } from "./components/ThreadView";
import { useConsole } from "./lib/useConsole";

export function App() {
  const c = useConsole();
  const [navOpen, setNavOpen] = useState(false);
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), 30_000);
    return () => clearInterval(t);
  }, []);
  useEffect(() => { setNavOpen(false); }, [c.route.name, c.threadId]);

  return (
    <div className={`app${navOpen ? " nav-open" : ""}`}>
      <Sidebar
        agents={c.agents}
        threads={c.threads}
        agentId={c.agent?.id}
        threadId={c.threadId}
        route={c.route.name}
        busyThread={c.busyThread}
        dashboardMeta={dashboardMeta(c.cards, now)}
        now={now}
        waiting={c.inbox?.waiting ?? 0}
        info={c.info}
        waitingThreads={new Set((c.inbox?.requests ?? []).filter((r) => r.state === "pending" && r.mayApprove).map((r) => r.threadId))}
        onAgent={c.selectAgent}
        onThread={(id) => (location.hash = `#/t/${id}`)}
        onNewThread={c.newThread}
      />
      {/* Only an agent behind Cloudflare Access gives a sign-out path. */}
      {c.info.signOut && <PasskeyAlert />}
      <button type="button" className="scrim" aria-label="Close the sidebar" onClick={() => setNavOpen(false)} />
      {c.route.name === "thread" && c.agent && (
        <ThreadView
          agent={c.agent}
          thread={c.thread}
          busy={c.busy}
          onMenu={() => setNavOpen(true)}
          actions={{
            send: (t, voice) => void c.send(t, { voice }), action: c.action, decide: c.decideDirect, addToDashboard: c.addToDashboard,
            me: c.info.user,
            view: (id) => {
              const r = c.inbox?.requests.find((x) => x.id === id);
              return r ? { mayApprove: r.mayApprove, waitsFor: r.waitsFor, mine: r.mine } : undefined;
            },
            addMember: c.thread?.kind === "channel" ? (email, history) => c.addToChannel(c.thread!.id, email, history) : undefined,
            candidates: c.thread?.kind === "channel" ? () => c.candidates(c.thread!.id) : undefined,
            removeMember: c.thread?.kind === "channel" ? (email) => c.removeFromChannel(c.thread!.id, email) : undefined,
          }}
          onRename={c.thread ? (title) => c.renameThread(c.thread!.id, title) : undefined}
          onPin={c.thread && c.thread.kind !== "channel" ? () => c.pinThread(c.thread!.id) : undefined}
          onPurpose={c.thread?.kind === "channel" ? (p) => c.setPurpose(c.thread!.id, p) : undefined}
        />
      )}
      {c.route.name === "thread" && !c.agent && (
        <main className="main"><div className="blank">No agent is connected. Use “Connect an agent” in the sidebar.</div></main>
      )}
      {c.route.name === "connect" && !c.single && (
        <Connect agents={c.agents} onConnect={c.connect} onRemove={c.removeAgent} onClose={() => history.back()} />
      )}
      {c.route.name === "people" && c.agent && <People agent={c.agent} onMenu={() => setNavOpen(true)} />}
      {c.route.name === "connect" && c.single && <main className="main"><div className="blank">This console is for {c.agent?.name ?? "one agent"} only.</div></main>}
      {c.route.name === "approvals" && (
        <Approvals inbox={c.inbox} error={c.inboxError} threads={c.threads} now={now} onDecide={c.decideInInbox} onMenu={() => setNavOpen(true)} />
      )}
      {c.route.name === "dashboard" && (
        <Dashboard
          agents={c.agents}
          cards={c.cards}
          threads={c.threads}
          busy={c.busyMap}
          error={c.dashError}
          now={now}
          onAsk={(text, to) => c.send(text, { to })}
          onRemove={(card) => void c.deleteCard(card)}
          onMenu={() => setNavOpen(true)}
        />
      )}
    </div>
  );
}

function dashboardMeta(cards: { updatedAt: string }[], now: number): string {
  if (cards.length === 0) return "No cards yet";
  const change = lastChange(cards as never);
  return `${cards.length} card${cards.length === 1 ? "" : "s"} · updated ${change ? ago(change.at, now) : ""}`;
}
