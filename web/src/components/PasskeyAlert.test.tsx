// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";
import { PasskeyAlert } from "./PasskeyAlert";
import { setupURL } from "../lib/passkey";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const identity = (type: string) => ({ email: "pat@example.com", user_uuid: "u-1", iat: 1765000000, idp: { id: "idp-1", type } });
const answer = (body: unknown) => vi.fn(async () => new Response(JSON.stringify(body), { status: 200 })) as unknown as typeof fetch;

async function render(fetchFn: typeof fetch) {
  const host = document.createElement("div");
  document.body.append(host);
  await act(async () => createRoot(host).render(<PasskeyAlert fetchFn={fetchFn} />));
  await act(async () => new Promise((r) => setTimeout(r, 0)));
  return host;
}

afterEach(() => {
  document.body.innerHTML = "";
  sessionStorage.clear();
});

describe("PasskeyAlert", () => {
  it("shows after an email-code sign-in", async () => {
    const host = await render(answer(identity("onetimepin")));
    expect(host.textContent).toContain("Face ID or a fingerprint");
    const setup = host.querySelector("a")!;
    expect(setup.textContent).toBe("Set up a passkey");
    expect(setup.getAttribute("href")).toBe(setupURL());
    expect(host.querySelector("button")?.textContent).toBe("Not now");
  });

  it("does not show after a passkey sign-in", async () => {
    const host = await render(answer(identity("passkeys")));
    expect(host.innerHTML).toBe("");
  });

  it("does not show when the fetch fails", async () => {
    const host = await render(vi.fn(async () => { throw new TypeError("network"); }) as unknown as typeof fetch);
    expect(host.innerHTML).toBe("");
    const host2 = await render(vi.fn(async () => new Response("no", { status: 401 })) as unknown as typeof fetch);
    expect(host2.innerHTML).toBe("");
  });

  it("does not show when the idp type is missing", async () => {
    const host = await render(answer({ email: "pat@example.com" }));
    expect(host.innerHTML).toBe("");
  });

  it("hides on Not now for this sign-in, and shows again at the next sign-in", async () => {
    const host = await render(answer(identity("onetimepin")));
    await act(async () => host.querySelector("button")!.click());
    expect(host.innerHTML).toBe("");
    expect((await render(answer(identity("onetimepin")))).innerHTML).toBe("");
    const next = { ...identity("onetimepin"), iat: 1765003600 };
    expect((await render(answer(next))).textContent).toContain("Set up a passkey");
  });
});

describe("setupURL", () => {
  it("signs out of Access and comes back to the console", () => {
    expect(setupURL("https://agent.example.com")).toBe("/cdn-cgi/access/logout?returnTo=https%3A%2F%2Fagent.example.com%2F");
  });
});
