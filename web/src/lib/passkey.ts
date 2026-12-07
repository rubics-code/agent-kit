// The "Set up a passkey" alert. Cloudflare Access tells the page how the
// person signed in. After a sign-in with the email One-time PIN, the console
// shows the alert, because a passkey is faster on a phone.

// Identity is the part of GET /cdn-cgi/access/get-identity that the alert uses.
export type Identity = {
  email?: string;
  user_uuid?: string;
  iat?: number;
  idp?: { id?: string; type?: string };
};

// ONE_TIME_PIN is the identity provider type of the Access email code.
export const ONE_TIME_PIN = "onetimepin";

const KEY = "passkey-alert:not-now:";

// fetchIdentity reads the Access identity of this sign-in on the same origin.
// The browser sends the CF_Authorization cookie. It gives undefined on an
// error, so the console shows no alert.
export async function fetchIdentity(fetchFn: typeof fetch = (...a) => fetch(...a)): Promise<Identity | undefined> {
  try {
    const res = await fetchFn("/cdn-cgi/access/get-identity", { credentials: "same-origin", headers: { Accept: "application/json" } });
    if (!res.ok) return undefined;
    const body = (await res.json()) as unknown;
    return body && typeof body === "object" ? (body as Identity) : undefined;
  } catch {
    return undefined;
  }
}

// signInKey names one sign-in: the person and the time of the sign-in. A new
// email-code sign-in gets a new key, so the alert shows again.
export function signInKey(id: Identity): string {
  return KEY + (id.user_uuid ?? id.email ?? "") + ":" + (id.iat ?? "");
}

// wantsAlert is true when the person signed in with the email code and did
// not select "Not now" for this sign-in.
export function wantsAlert(id: Identity | undefined, store: Pick<Storage, "getItem"> | undefined = session()): boolean {
  if (id?.idp?.type !== ONE_TIME_PIN) return false;
  try {
    return store?.getItem(signInKey(id)) !== "1";
  } catch {
    return true;
  }
}

// notNow hides the alert for this sign-in only.
export function notNow(id: Identity, store: Pick<Storage, "setItem"> | undefined = session()): void {
  try {
    store?.setItem(signInKey(id), "1");
  } catch {
    // Private mode can refuse storage. The alert then shows at the next load.
  }
}

// setupURL ends the Access session and comes back to this page. Access then
// shows its login page, where the person selects "Sign in with a passkey" and
// "Don't have a passkey? Set one up".
export function setupURL(origin: string = location.origin): string {
  return "/cdn-cgi/access/logout?returnTo=" + encodeURIComponent(origin + "/");
}

function session(): Storage | undefined {
  try {
    return globalThis.sessionStorage;
  } catch {
    return undefined;
  }
}
