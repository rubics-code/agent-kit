import { expect, test, type Page } from "@playwright/test";

// The console on a phone, where a person counts stock in a cold room. The
// dev agent runs the fake model, so no call leaves this machine.

test.beforeEach(async ({ page }) => {
  await page.addInitScript(() => {
    navigator.mediaDevices.getUserMedia = async () => {
      const ctx = new AudioContext();
      const osc = ctx.createOscillator();
      const dest = ctx.createMediaStreamDestination();
      osc.connect(dest);
      osc.start();
      return dest.stream;
    };
  });
  await page.goto("/");
  await expect(page.getByLabel("Message devagent")).toBeVisible();
});

async function noSideScroll(page: Page) {
  const [scroll, width] = await page.evaluate(() => [document.documentElement.scrollWidth, innerWidth]);
  expect(scroll).toBeLessThanOrEqual(width);
}

test("the composer fits a phone and does not make iOS zoom", async ({ page }) => {
  const box = page.getByLabel("Message devagent");
  await expect(box).toHaveAttribute("placeholder", "Message devagent");
  expect(await box.evaluate((el) => parseFloat(getComputedStyle(el).fontSize))).toBeGreaterThanOrEqual(16);
  await noSideScroll(page);
});

test("an approval card fits, and Approve is a 44px tap target", async ({ page }) => {
  const box = page.getByLabel("Message devagent");
  await box.fill("Write a note called Cold room with the text: 6 kegs of Oasis, 2 cartons of cans.");
  await box.press("Enter");
  const card = page.getByRole("region", { name: "Approval: write_note" });
  const approve = card.getByRole("button", { name: "Approve" });
  await expect(approve).toBeVisible();
  for (const b of [approve, card.getByRole("button", { name: "Reject" })]) {
    expect((await b.boundingBox())!.height).toBeGreaterThanOrEqual(44);
  }
  await noSideScroll(page);
  await approve.tap();
  await expect(page.getByText('The note "Cold room" is written.')).toBeVisible();
});

test("the sidebar opens as a drawer and closes", async ({ page }) => {
  await page.getByRole("button", { name: "Open the sidebar" }).tap();
  const nav = page.getByRole("navigation", { name: "Agents" });
  await expect(nav).toBeInViewport();
  await page.getByRole("button", { name: "Close the sidebar" }).tap({ position: { x: 360, y: 400 } });
  await expect(nav).not.toBeInViewport();
});

test("a cancelled touch stops the recording", async ({ page }) => {
  const talk = page.getByRole("button", { name: "Hold to talk to devagent" });
  const upload = page.waitForRequest((r) => r.url().endsWith("/kit/transcribe"), { timeout: 2000 }).then(() => true, () => false);
  await talk.dispatchEvent("pointerdown", { pointerType: "touch", isPrimary: true, button: 0, buttons: 1 });
  const recording = page.getByRole("status", { name: "Recording" });
  await expect(recording).toBeVisible();
  await page.waitForTimeout(600);
  await page.getByRole("button", { name: "Release to send" }).dispatchEvent("pointercancel", { pointerType: "touch", isPrimary: true });
  await expect(recording).toBeHidden();
  expect(await upload).toBe(false);
});
