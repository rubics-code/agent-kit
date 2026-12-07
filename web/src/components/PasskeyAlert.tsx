import { useEffect, useState } from "react";
import { fetchIdentity, notNow, setupURL, wantsAlert, type Identity } from "../lib/passkey";

// PasskeyAlert asks a person who signed in with the Access email code to set
// up a passkey. Show it only when the agent runs behind Access.
export function PasskeyAlert({ fetchFn }: { fetchFn?: typeof fetch }) {
  const [id, setId] = useState<Identity>();
  useEffect(() => {
    let live = true;
    void fetchIdentity(fetchFn).then((i) => {
      if (live && wantsAlert(i)) setId(i);
    });
    return () => { live = false; };
  }, [fetchFn]);
  if (!id) return null;
  return (
    <div className="passkey-alert" role="status">
      <p>Use a passkey to sign in faster with Face ID or a fingerprint.</p>
      <div className="btn-row">
        <a className="btn primary" href={setupURL()}>Set up a passkey</a>
        <button type="button" className="btn" onClick={() => { notNow(id); setId(undefined); }}>Not now</button>
      </div>
    </div>
  );
}
