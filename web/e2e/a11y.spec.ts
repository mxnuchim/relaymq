// The accessibility audit, against a real broker:
//   - axe (WCAG 2.0–2.2 A and AA rules) on every screen and overlay;
//   - every Tab stop is visible and shows a focus indicator;
//   - with reduced motion, nothing moves by transform: state changes are
//     cross-fades and counters, never slides or travelling tokens.
// The VoiceOver pass is manual and is recorded in journal/EXECUTION.md.
import AxeBuilder from "@axe-core/playwright";
import { expect, type Page } from "@playwright/test";
import { test, type Broker } from "./broker";

const TAGS = ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"];

async function axe(page: Page, where: string) {
  // Let entrances finish first: a fading element is, for a moment, lower in
  // contrast than it will ever be at rest. Endless ones (spinners, pulses)
  // are not waited for.
  await page.waitForFunction(() => document.getAnimations().every((a) => a.playState !== "running" || a.effect?.getComputedTiming().iterations === Infinity || a.effect?.getComputedTiming().endTime === Infinity), null, { timeout: 5000 }).catch(() => {});
  const { violations } = await new AxeBuilder({ page }).withTags(TAGS).analyze();
  const report = violations.map((v) => `${v.id} (${v.impact}): ${v.help}\n${v.nodes.map((n) => `    ${n.target.join(" ")}: ${n.failureSummary?.split("\n").slice(1).join(" ")}`).join("\n")}`);
  expect(report, `axe on ${where}`).toEqual([]);
}

/** A queue with every kind of message in it: done, waiting, leased, delayed and dead. */
async function populate(b: Broker) {
  const q = "emails";
  await b.api("PUT", `/v1/queues/${q}`, { max_attempts: 1, lease_ms: 60000 });
  for (let i = 0; i < 8; i++) await b.api("POST", `/v1/queues/${q}/messages`, { body: { to: `user${i}@example.com` } });
  await b.api("POST", `/v1/queues/${q}/messages`, { body: { later: true }, delay_ms: 600_000 });
  const take = async () => (await b.api<{ id: number } | null>("POST", `/v1/queues/${q}/receive?consumer=worker-1&wait=0s`)).data!.id;
  await b.api("POST", `/v1/queues/${q}/messages/${await take()}/ack`, { consumer: "worker-1" });
  await b.api("POST", `/v1/queues/${q}/messages/${await take()}/nack`, { consumer: "worker-1" }); // dead: one attempt
  await take(); // stays leased
}

test("axe finds nothing on any screen or overlay", async ({ page, broker }) => {
  // The empty state first, before any queue exists.
  await page.goto(broker.url);
  await expect(page.getByRole("button", { name: "Start a simulation" })).toBeVisible();
  await axe(page, "the empty state");

  await page.goto("about:blank");
  await page.goto(broker.url);
  await populate(broker);
  await expect(page.getByRole("link", { name: /emails/ }).first()).toBeVisible();
  await axe(page, "the overview");

  await page.goto(`${broker.url}#/q/emails`);
  await expect(page.getByRole("heading", { name: "emails", level: 1 })).toBeVisible();
  await axe(page, "the queue page");

  await page.getByRole("list", { name: /seen by this tab/ }).getByRole("link").first().click();
  await expect(page.getByTestId("message-drawer")).toBeVisible();
  await page.waitForTimeout(400);
  await axe(page, "the message drawer");
  await page.keyboard.press("Escape");

  await page.goto(`${broker.url}#/q/emails/dead`);
  await expect(page.getByRole("heading", { name: /^Dead letters/ })).toBeVisible();
  await page.getByRole("button", { name: "Body" }).first().click();
  await axe(page, "the dead-letters tab, with a body open");

  await page.keyboard.press("/");
  await expect(page.getByRole("dialog")).toBeVisible();
  await page.keyboard.type("999");
  await page.keyboard.press("Enter");
  await page.waitForTimeout(300);
  await axe(page, "jump to a message, with an error");
  await page.keyboard.press("Escape");

  await page.goto(`${broker.url}#/`);
  await page.getByRole("button", { name: "Simulate" }).click();
  await page.getByTestId("sim-panel").getByRole("button", { name: "Start simulation" }).click();
  await expect(page.getByTestId("sim-chip-sim-1")).toBeVisible();
  await page.waitForTimeout(400);
  await axe(page, "the simulation panel, running");
  await page.getByTestId("sim-chip-sim-1").click();
  await expect(page.getByRole("menu")).toBeVisible();
  await page.waitForTimeout(250);
  await axe(page, "a simulated consumer's menu");
  await page.keyboard.press("Escape");
  await page.getByTestId("sim-panel").getByRole("button", { name: "Stop" }).click();
});

test("every Tab stop is visible and shows a focus indicator", async ({ page, broker }) => {
  await populate(broker);
  for (const [where, path] of [
    ["overview", "#/"],
    ["queue page", "#/q/emails"],
    ["dead letters", "#/q/emails/dead"],
  ] as const) {
    await page.goto(`${broker.url}${path}`);
    await page.waitForTimeout(500);
    await page.locator("body").focus();
    const seen = new Set<string>();
    for (let i = 0; i < 60; i++) {
      await page.keyboard.press("Tab");
      const stop = await page.evaluate(() => {
        const el = document.activeElement as HTMLElement | null;
        if (!el || el === document.body) return null;
        const r = el.getBoundingClientRect();
        const cs = getComputedStyle(el);
        const ring = (cs.outlineStyle !== "none" && parseFloat(cs.outlineWidth) > 0) || (cs.boxShadow !== "none" && cs.boxShadow !== "");
        const name = `${el.tagName.toLowerCase()} "${(el.getAttribute("aria-label") ?? el.textContent ?? "").trim().slice(0, 40)}"`;
        const onScreen = r.width > 0 && r.height > 0 && r.bottom > 0 && r.right > 0 && r.top < innerHeight && r.left < innerWidth;
        return { name, ring, onScreen, key: `${name}@${Math.round(r.left)},${Math.round(r.top)}` };
      });
      if (!stop) continue;
      if (seen.has(stop.key)) break; // wrapped around
      seen.add(stop.key);
      expect(stop.onScreen, `${where}: ${stop.name} is on screen when focused`).toBe(true);
      expect(stop.ring, `${where}: ${stop.name} shows a focus indicator`).toBe(true);
    }
    expect(seen.size, `${where} has tab stops`).toBeGreaterThan(3);
  }
});

test("with reduced motion, nothing moves by transform", async ({ browser, broker }) => {
  const context = await browser.newContext({ reducedMotion: "reduce", viewport: { width: 1440, height: 900 }, colorScheme: "dark" });
  const page = await context.newPage();
  await page.goto(broker.url);
  await page.getByRole("button", { name: "Start a simulation" }).click();
  await expect(page.getByText("Reduced motion: rates instead of moving tokens")).toBeVisible();
  // Collect every animation that runs for three seconds of live traffic, the
  // panel opening and closing, and a menu.
  await page.evaluate(() => {
    const w = window as unknown as { __moving: Set<string> };
    w.__moving = new Set();
    const look = () => {
      for (const a of document.getAnimations()) {
        const fx = a.effect as KeyframeEffect | null;
        const frames = fx?.getKeyframes() ?? [];
        // Spinners keep turning, slowed to a third (INTERFACE D-012): a
        // loading indicator that stops looks like a hang.
        const name = (a as CSSAnimation).animationName ?? "";
        if (name === "spin" || name.endsWith("-spin") || /_spin_/.test(name)) continue;
        // It moves only if a transform changes between keyframes; a fixed
        // scale under an opacity fade is not motion.
        const distinct = (k: "transform" | "translate" | "scale") => new Set(frames.map((f) => String(f[k] ?? "none"))).size > 1;
        const moves = distinct("transform") || distinct("translate") || distinct("scale");
        const dur = Number(fx?.getComputedTiming().duration ?? 0);
        if (moves && dur > 0) {
          const t = fx?.target as HTMLElement | null;
          w.__moving.add(`${name || "js"} on ${t?.className || t?.tagName}`);
        }
      }
      requestAnimationFrame(look);
    };
    requestAnimationFrame(look);
  });
  await page.waitForTimeout(3000);
  await page.getByTestId("sim-chip-sim-1").click();
  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "Close the simulation panel" }).click();
  await page.waitForTimeout(500);
  await page.getByRole("button", { name: "Simulating" }).click();
  await page.waitForTimeout(500);
  const moving = await page.evaluate(() => [...(window as unknown as { __moving: Set<string> }).__moving]);
  expect(moving, "animations that move things under reduced motion").toEqual([]);
  await page.getByTestId("sim-panel").getByRole("button", { name: "Stop" }).click();
  await context.close();
});
