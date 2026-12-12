// Failure simulation against a real broker: start it from the empty state,
// shape it, crash and slow consumers from the flow view, stop it cleanly;
// then close a tab mid-run and check that it gave its leases back and that
// the next visit explains what was left. Screenshots go to test-results/shots.
import { expect, type Page } from "@playwright/test";
import { test, type Broker } from "./broker";

type Stats = { ready: number; leased: number; acked: number; delayed: number; dead: number };
type Snap = { config: { lease_ms: number }; stats: Stats };
type Ev = { type: string; consumer?: string; message_id: number };

const sandbox = async (b: Broker) => (await b.api<Snap>("GET", "/v1/queues/sandbox")).data;

/** Resolves with the first sandbox event that matches, read from the broker's own stream. */
function waitForEvent(b: Broker, match: (e: Ev) => boolean, timeoutMs: number): Promise<Ev> {
  const ctl = new AbortController();
  const timer = setTimeout(() => ctl.abort(), timeoutMs);
  return (async () => {
    try {
      const res = await fetch(`${b.url}/v1/queues/sandbox/events`, { signal: ctl.signal });
      const reader = res.body!.pipeThrough(new TextDecoderStream()).getReader();
      let buf = "";
      for (;;) {
        const { value, done } = await reader.read();
        if (done) throw new Error("stream ended");
        buf += value;
        let nl: number;
        while ((nl = buf.indexOf("\n")) >= 0) {
          const line = buf.slice(0, nl);
          buf = buf.slice(nl + 1);
          if (!line.startsWith("data:")) continue;
          const e = JSON.parse(line.slice(5)) as Ev;
          if (match(e)) return e;
        }
      }
    } catch (err) {
      if (ctl.signal.aborted) throw new Error(`no matching event within ${timeoutMs}ms`, { cause: err });
      throw err;
    } finally {
      clearTimeout(timer);
      ctl.abort();
    }
  })();
}

/** Moves a slider with the keyboard: Home, then n steps right. */
async function slide(page: Page, label: string, steps: number) {
  const s = page.getByRole("slider", { name: label });
  await s.focus();
  await s.press("Home");
  for (let i = 0; i < steps; i++) await s.press("ArrowRight");
}

async function until(fn: () => Promise<boolean>, timeoutMs: number, what: string) {
  const end = Date.now() + timeoutMs;
  while (Date.now() < end) {
    if (await fn()) return;
    await new Promise((r) => setTimeout(r, 100));
  }
  throw new Error(`timed out after ${timeoutMs}ms waiting for ${what}`);
}

test("start from nothing, crash and slow consumers on the flow, stop cleanly", async ({ page, broker }) => {
  const errors: string[] = [];
  page.on("console", (m) => m.type() === "error" && errors.push(m.text()));
  page.on("pageerror", (e) => errors.push(e.message));
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(broker.url);

  await page.getByRole("button", { name: "Start a simulation" }).click();
  const panel = page.getByTestId("sim-panel");
  await expect(panel.getByRole("heading", { name: "Simulation" })).toBeFocused();
  await expect(panel).toContainText("Running for");
  expect((await sandbox(broker)).config.lease_ms, "the simulator made the sandbox with short leases").toBe(5000);

  // Shape it: no failures, two-second jobs, so consumers are mid-job most of the time.
  await panel.getByRole("button", { name: "Healthy" }).click();
  await expect(panel.getByRole("button", { name: "Healthy" })).toHaveAttribute("aria-pressed", "true");
  await slide(page, "Work per message", 9);
  await expect(panel.getByRole("slider", { name: "Work per message" })).toHaveAttribute("aria-valuetext", "About 2s per message");
  await expect(panel.getByRole("button", { name: "Healthy" }), "a custom mix is no scenario").toHaveAttribute("aria-pressed", "false");

  // Simulated consumers on the flow are buttons with a SIM badge.
  const chip1 = page.getByTestId("sim-chip-sim-1");
  await expect(chip1).toBeVisible();
  await expect(chip1).toContainText("SIM");
  await until(async () => (await sandbox(broker)).stats.acked > 0, 10_000, "the first ack");

  // Crash sim-1 from the flow, with the keyboard only. It must crash while
  // holding a message, so the broker has a lease to take back. The panel
  // shows "Working on" up to half a second late, so sim-1 can finish its job
  // between that check and the crash; the panel then says it held nothing,
  // and the test restarts it and tries again.
  const expired = waitForEvent(broker, (e) => e.type === "lease_expired" && e.consumer === "sim-1", 40_000);
  const row1 = panel.getByRole("listitem").filter({ hasText: "sim-1" });
  const menu = page.getByRole("menu", { name: "Do something to sim-1" });
  for (let attempt = 1; ; attempt++) {
    await until(async () => /Working on #\d+/.test((await row1.textContent()) ?? ""), 5000, "sim-1 to be mid-job");
    await chip1.focus();
    await page.keyboard.press("Enter");
    await expect(menu).toBeVisible();
    await expect(menu.getByRole("menuitem", { name: /Crash it/ })).toBeFocused();
    if (attempt === 1) {
      await page.waitForTimeout(250); // let the menu finish fading in
      await page.screenshot({ path: "test-results/shots/sim-menu-1440.png" });
    }
    await page.keyboard.press("Enter");
    await expect(menu).toBeHidden();
    await expect(chip1, "focus goes back to the chip").toBeFocused();
    await expect(chip1).toContainText("crashed");
    await expect(row1).toContainText("Crashed");
    if (/abandoned its lease on #\d+/.test((await row1.textContent()) ?? "")) break;
    expect(attempt, "sim-1 crashed holding a message within 4 tries").toBeLessThan(4);
    await expect(row1, "a consumer that crashed idle says it held nothing").toContainText("held nothing");
    await panel.getByRole("button", { name: "Restart sim-1" }).click();
  }
  const lost = await expired;
  expect(lost.consumer, "the broker took back the lease sim-1 abandoned").toBe("sim-1");

  for (const width of [1280, 1440, 1920]) {
    await page.setViewportSize({ width, height: 900 });
    await page.waitForTimeout(300);
    await page.screenshot({ path: `test-results/shots/sim-${width}.png` });
  }
  await page.setViewportSize({ width: 1440, height: 900 });

  // Restart it from the panel this time.
  await panel.getByRole("button", { name: "Restart sim-1" }).click();
  await expect(chip1).not.toContainText("crashed");

  // Slow sim-2 from the flow: it keeps its message by extending the lease.
  const extended = waitForEvent(broker, (e) => e.type === "lease_extended" && e.consumer === "sim-2", 8000);
  await page.getByTestId("sim-chip-sim-2").click();
  await page.getByRole("menuitem", { name: /Make it slow/ }).click();
  await expect(page.getByTestId("sim-chip-sim-2")).toContainText("slow");
  await expect(panel.getByRole("button", { name: "Slow down sim-2" })).toHaveAttribute("aria-pressed", "true");
  await extended;

  // Stop: everything held goes back at once, long before any 5s lease would run out.
  await panel.getByRole("button", { name: "Stop" }).click();
  await expect(panel).toContainText("Not running");
  await until(async () => (await sandbox(broker)).stats.leased === 0, 1500, "every lease to be given back");
  await expect(page.getByRole("button", { name: "Simulate" })).toBeVisible();

  // Escape closes the panel and focus returns to what opened it.
  await page.getByRole("slider", { name: "Consumers" }).focus();
  await page.keyboard.press("Escape");
  await expect(panel).toBeHidden();
  expect(errors).toEqual([]);
});

test("closing a tab mid-run gives back its leases, and the next visit explains the leftovers", async ({ page, context, broker }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(broker.url);
  await page.getByRole("button", { name: "Start a simulation" }).click();
  const panel = page.getByTestId("sim-panel");
  await panel.getByRole("button", { name: "Overloaded" }).click();
  await until(async () => (await sandbox(broker)).stats.leased >= 2 && (await sandbox(broker)).stats.ready > 10, 10_000, "a backlog with work in hand");

  // A second tab sees the run and will not start another with the same names.
  const other = await context.newPage();
  await other.setViewportSize({ width: 1440, height: 900 });
  await other.goto(broker.url);
  await other.getByRole("button", { name: "Simulate" }).click();
  const otherPanel = other.getByTestId("sim-panel");
  await expect(otherPanel).toContainText("already running in another tab");
  await expect(otherPanel.getByRole("button", { name: "Start simulation" })).toBeDisabled();
  await other.close();

  // Leave the page. pagehide nacks what the consumers hold, with keepalive.
  await page.goto("about:blank");
  await until(async () => (await sandbox(broker)).stats.leased === 0, 2000, "the closing tab's leases to come back");
  const left = await sandbox(broker);

  const next = await context.newPage();
  await next.setViewportSize({ width: 1440, height: 900 });
  await next.goto(broker.url);
  const notice = next.getByRole("region", { name: "Left over from an earlier simulation" });
  await expect(notice).toContainText("when its tab closed");
  await expect(notice).toContainText(/gave back the \d+ messages? they were working on/);
  await expect(notice).toContainText(/left over from it, waiting for a consumer/);
  expect(left.stats.ready + left.stats.delayed).toBeGreaterThan(0);
  await next.waitForTimeout(300);
  await next.screenshot({ path: "test-results/shots/sim-leftover-1440.png" });

  // Drain it from the notice.
  await notice.getByRole("button", { name: "Drain it" }).click();
  const drainPanel = next.getByTestId("sim-panel");
  await expect(drainPanel.getByRole("button", { name: "Drain" })).toHaveAttribute("aria-pressed", "true");
  await expect(notice, "the notice goes once a run starts").toBeHidden();
  await until(async () => {
    const st = (await sandbox(broker)).stats;
    return st.ready === 0 && st.delayed === 0 && st.leased === 0;
  }, 30_000, "the sandbox to drain");
  await drainPanel.getByRole("button", { name: "Stop" }).click();
  await expect(drainPanel).toContainText("Not running");
});

test("after a simulation, removing the sandbox takes the broker back to no queues", async ({ page, broker }) => {
  await page.goto(broker.url);
  await expect(page.getByRole("heading", { name: "No queues yet" }), "an empty broker shows its empty state").toBeVisible();

  await page.getByRole("button", { name: "Start a simulation" }).click();
  const panel = page.getByTestId("sim-panel");
  await until(async () => ((await sandbox(broker))?.stats.acked ?? 0) > 0, 15_000, "the simulation to ack something");
  await panel.getByRole("button", { name: "Stop" }).click();

  const remove = panel.getByRole("button", { name: "Remove sandbox queue" });
  await expect(remove, "once stopped, the panel offers to remove the sandbox").toBeVisible();
  await page.screenshot({ path: "test-results/shots/sim-remove-1440.png" });
  await remove.click();

  await expect(panel, "removing closes the panel").toBeHidden();
  await expect(page.getByRole("heading", { name: "No queues yet" }), "the overview is back to its empty state").toBeVisible();
  await expect(page.getByText("Removed the sandbox queue"), "a toast confirms it").toBeVisible();
  const list = await broker.api<{ queues: { name: string }[] }>("GET", "/v1/queues");
  expect(list.data?.queues, "the broker holds no queues").toEqual([]);
});
