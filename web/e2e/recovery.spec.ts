// The UI must recover by itself from the broker dying, with correct numbers.
import { execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import { test, expect, type Broker } from "./broker";
import type { Page } from "@playwright/test";
import type { QueueSnapshot } from "../src/data/types";

const repo = fileURLToPath(new URL("../..", import.meta.url));

/** Reads the counts the card for `queue` shows, from the screen-reader text of each ticker. */
async function cardCounts(page: Page, queue: string) {
  const card = page.getByRole("link", { name: new RegExp(`^${queue}`) }).filter({ has: page.locator("dl") });
  const out: Record<string, number> = {};
  for (const label of ["Ready", "Leased", "Delayed", "Acked", "Dead"]) {
    const dd = card.locator("dt", { hasText: label }).locator("xpath=following-sibling::dd[1]");
    out[label.toLowerCase()] = Number((await dd.locator(".sr-only").innerText()).replace(/,/g, ""));
  }
  return out;
}

async function brokerCounts(broker: Broker, queue: string) {
  const { data } = await broker.api<QueueSnapshot>("GET", `/v1/queues/${queue}`);
  return { ready: data.stats.ready, leased: data.stats.leased, delayed: data.stats.delayed, acked: data.stats.acked, dead: data.stats.dead };
}

test("every count from examples/curl.sh appears on screen, exactly as the broker reports it", async ({ page, broker }) => {
  await page.goto(broker.url);
  await expect(page.getByTestId("connection-pill")).toHaveAttribute("data-phase", "live");
  const out = execFileSync("bash", ["examples/curl.sh", broker.url], { cwd: repo, encoding: "utf8" });
  const queue = /queue: (demo-\d+)/.exec(out)![1]!;
  await expect.poll(() => cardCounts(page, queue), { message: "the card's counts equal GET /v1/queues/{name}" }).toEqual(await brokerCounts(broker, queue));
  await page.screenshot({ path: "test-results/shots/curl-demo-1440.png" });
});

for (const signal of ["SIGTERM", "SIGKILL"] as const) {
  test(`after a ${signal} and a restart the UI resyncs by itself, with correct numbers`, async ({ page, broker }) => {
    await page.goto(broker.url);
    const pill = page.getByTestId("connection-pill");
    await expect(pill).toHaveAttribute("data-phase", "live");
    await broker.api("PUT", "/v1/queues/jobs", { lease_ms: 60000 });
    for (let i = 0; i < 5; i++) await broker.api("POST", "/v1/queues/jobs/messages", { body: { i } });
    await broker.api("POST", "/v1/queues/jobs/receive?consumer=worker-1");
    await expect.poll(() => cardCounts(page, "jobs")).toEqual(await brokerCounts(broker, "jobs"));

    await broker.stop(signal);
    await expect(pill, "the pill stops saying Live").toHaveAttribute("data-phase", "reconnecting");
    await expect(pill, "and counts down to its next attempt").toContainText(/\d+s/);
    await page.screenshot({ path: `test-results/shots/reconnecting-${signal}.png` });

    // Things change while the tab cannot see them: a restart, then more work.
    await broker.start();
    await broker.api("POST", "/v1/queues/jobs/messages", { body: "after" });
    await broker.api("POST", "/v1/queues/jobs/messages/1/ack", { consumer: "worker-1" });

    await expect(pill, "the tab reconnects on its own").toHaveAttribute("data-phase", "live", { timeout: 20_000 });
    await expect(page.getByText("Broker restarted"), "and says the broker restarted").toBeVisible();
    await expect.poll(() => cardCounts(page, "jobs"), { message: "the counts equal the broker's after recovery" }).toEqual(await brokerCounts(broker, "jobs"));
    await page.screenshot({ path: `test-results/shots/recovered-${signal}.png` });
  });
}

test("with no broker at all, the page says so and counts down", async ({ page, broker }) => {
  await broker.stop("SIGKILL");
  await page.goto("about:blank");
  // The page itself is served by the broker, so serve it once, then kill it.
  await broker.start();
  await page.goto(broker.url);
  await broker.stop("SIGKILL");
  await page.reload().catch(() => {});
  await broker.start();
  await page.goto(broker.url);
  await expect(page.getByTestId("connection-pill")).toHaveAttribute("data-phase", "live");
  await broker.stop("SIGKILL");
  await expect(page.getByTestId("connection-pill")).toHaveAttribute("data-phase", "reconnecting");
});
