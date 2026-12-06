import { useCallback, useEffect, useState } from "react";
import type { Agent } from "../lib/storage";
import { area, fetchPeople, putPerson, removePerson, rightsText, setName, type People as PeopleData } from "../lib/people";
import { IconMenu } from "./icons";

// People is the admin's page: who may use the agent, and what each role
// may do. The rights come from the agent's rules.
export function People({ agent, onMenu }: { agent: Agent; onMenu: () => void }) {
  const [data, setData] = useState<PeopleData>();
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [email, setEmail] = useState("");
  const [role, setRole] = useState("");

  const load = useCallback(async () => {
    try {
      setData(await fetchPeople(agent, location.origin));
      setError(undefined);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    }
  }, [agent]);
  useEffect(() => { void load(); }, [load]);

  const act = async (f: () => Promise<void>) => {
    setBusy(true);
    try {
      await f();
      await load();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const roles = data?.roles ?? [];
  const areas = new Map<string, NonNullable<PeopleData["tools"]>>();
  for (const t of data?.tools ?? []) {
    const a = area(t);
    areas.set(a, [...(areas.get(a) ?? []), t]);
  }

  return (
    <main className="main">
      <header className="dash-head">
        <div className="dash-title-row">
          <button type="button" className="icon-btn menu-btn" aria-label="Open the sidebar" onClick={onMenu}><IconMenu /></button>
          <h1>People</h1>
          <span className="meta">Who may use {agent.name}, and what each role may do</span>
        </div>
      </header>
      <div className="inbox">
        {error && <div className="error-line">{error}</div>}
        <section className="inbox-section" aria-label="People">
          <h2 className="side-label">People</h2>
          <div className="table-box">
            <table className="people-table">
              <thead><tr><th>Email</th><th>Name</th><th>Role</th><th><span className="sr-only">Actions</span></th></tr></thead>
              <tbody>
                {(data?.users ?? []).map((u) => (
                  <tr key={u.email}>
                    <td>{u.email}{u.email === data?.you ? " (you)" : ""}</td>
                    <td>
                      <label className="sr-only" htmlFor={`name-${u.email}`}>Name of {u.email}</label>
                      <input id={`name-${u.email}`} className="name-input" key={u.name ?? ""} defaultValue={u.name ?? ""} placeholder="Name" maxLength={60} disabled={busy}
                        onKeyDown={(e) => { if (e.key === "Enter") e.currentTarget.blur(); }}
                        onBlur={(e) => {
                          const n = e.target.value.trim();
                          if (n !== (u.name ?? "")) void act(() => setName(agent, u.email, n, location.origin));
                        }} />
                    </td>
                    <td>
                      <label className="sr-only" htmlFor={`role-${u.email}`}>Role of {u.email}</label>
                      <select id={`role-${u.email}`} value={u.role} disabled={busy}
                        onChange={(e) => {
                          const r = e.target.value;
                          if (confirm(`Change ${u.email} from ${u.role} to ${r}?`)) void act(() => putPerson(agent, u.email, r, location.origin));
                        }}>
                        {roles.map((r) => <option key={r} value={r}>{r}</option>)}
                      </select>
                    </td>
                    <td className="right">
                      <button type="button" className="btn" disabled={busy}
                        onClick={() => { if (confirm(`Remove ${u.email}? They can no longer use the agent.`)) void act(() => removePerson(agent, u.email, location.origin)); }}>Remove</button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <form className="add-person" onSubmit={(e) => {
            e.preventDefault();
            const r = role || roles[roles.length - 1] || "";
            if (!email.trim() || !r) return;
            void act(async () => { await putPerson(agent, email.trim(), r, location.origin); setEmail(""); });
          }}>
            <label htmlFor="new-email" className="sr-only">Email</label>
            <input id="new-email" type="email" placeholder="name@example.com" value={email} onChange={(e) => setEmail(e.target.value)} />
            <label htmlFor="new-role" className="sr-only">Role</label>
            <select id="new-role" value={role || roles[roles.length - 1] || ""} onChange={(e) => setRole(e.target.value)}>
              {roles.map((r) => <option key={r} value={r}>{r}</option>)}
            </select>
            <button type="submit" className="btn primary" disabled={busy}>Add a person</button>
          </form>
          <p className="meta">A new person also needs their email in the Cloudflare Access policy, or Access stops them at the sign-in page.</p>
        </section>

        <section className="inbox-section" aria-label="What each role may do">
          <h2 className="side-label">What each role may do</h2>
          <p className="meta">Read only. The roles come from the agent's code, so this table always matches what the agent does.</p>
          <div className="table-box">
            <table className="people-table">
              <thead><tr><th>Tool</th>{roles.map((r) => <th key={r}>{r}</th>)}</tr></thead>
              <tbody>
                {[...areas.entries()].map(([a, tools]) => (
                  <AreaRows key={a} name={a} tools={tools} roles={roles} admin={data?.admin} />
                ))}
              </tbody>
            </table>
          </div>
        </section>
      </div>
    </main>
  );
}

function AreaRows({ name, tools, roles, admin }: { name: string; tools: PeopleData["tools"]; roles: string[]; admin?: string }) {
  return (
    <>
      <tr className="area-row"><th colSpan={roles.length + 1} scope="colgroup">{name}</th></tr>
      {tools.map((t) => {
        const approvers = roles.filter((r) => r !== admin && t.roles[r]?.approve).map((r) => `an ${r}`);
        return (
          <tr key={t.name}>
            <td className="mono">{t.name}</td>
            {roles.map((r) => <td key={r} className={!t.roles[r]?.use ? "no" : !t.write || t.roles[r]?.approve ? "ok" : "warn"}>{rightsText(t.roles[r], approvers, t.write)}</td>)}
          </tr>
        );
      })}
    </>
  );
}
