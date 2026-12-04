// The dead-letters tab against a real broker: paging, bodies on demand,
// requeue (optimistic, rolled back on failure, and a real 409 race), keyboard
// focus, live arrivals, and the empty state. Screenshots go to
// test-results/shots for review.
import { expect } from "@playwright/test";
import { test, type Broker } from "./broker";

type DeadPage = { messages: { id: number }[]; total: number; next_after?: number };
/**
 * Kills exactly `n` messages: a queue that allows one attempt, n publishes,
 * then receive-and-nack until none is left. A fixed count, not a timed load,
 * so the test does not depend on how fast the machine's fsync is today.
 */
async function killMessages(b: Broker, q: string, n: number): Promise<void> {
  await b.api("PUT", `/v1/queues/${q}`, { max_attempts: 1 });
  const batch = 16;
  for (let i = 0; i < n; i += batch)
    await Promise.all(Array.from({ length: Math.min(batch, n - i) }, (_, k) => b.api("POST", `/v1/queues/${q}/messages`, { body: { n: i + k, pad: "x".repeat(24) } })));
  for (;;) {
    const got = await Promise.all(Array.from({ length: batch }, (_, k) => b.api<{ id: number } | null>("POST", `/v1/queues/${q}/receive?consumer=w${k}&wait=0s`)));
    const held = got.map((g, k) => ({ id: g.data?.id, k })).filter((h) => h.id !== undefined);
    if (held.length === 0) return;
    await Promise.all(held.map((h) => b.api("POST", `/v1/queues/${q}/messages/${h.id}/nack`, { consumer: `w${h.k}` })));
  }
}

const deadTotal = async (b: Broker, q: string) => (await b.api<DeadPage>("GET", `/v1/queues/${q}/dead?limit=1`)).data.total;

test("dead letters page, open, requeue and roll back, against real failures", async ({ page, broker }) => {
  const errors: string[] = [];
  page.on("console", (m) => m.type() === "error" && !/status of (500|409)/.test(m.text()) && errors.push(m.text()));
  await page.setViewportSize({ width: 1440, height: 900 });

  await killMessages(broker, "dl-0", 130);
  const total = await deadTotal(broker, "dl-0");
  expect(total, "every message died: more than two pages' worth").toBe(130);

  await page.goto(`${broker.url}#/q/dl-0/dead`);
  const panel = page.getByRole("region", { name: /^Dead letters/ });
  await expect(panel.getByRole("heading", { name: `Dead letters ${total}` })).toBeVisible();
  const rows = panel.getByRole("list", { name: /Dead letters in dl-0/ }).getByRole("listitem");
  await expect(rows, "the first page").toHaveCount(50);
  await expect(panel).toContainText(`Showing 50 of ${total}`);
  await expect(rows.first(), "each row says why it died and how many attempts it had").toContainText(/nacked on its last attempt\s*1 attempt/);

  // Paging.
  await panel.getByRole("button", { name: "Load 50 more" }).click();
  await expect(rows).toHaveCount(100);

  // A body, fetched on demand.
  const first = rows.first();
  await first.getByRole("button", { name: "Body" }).click();
  await expect(first.getByRole("button", { name: "Body" })).toHaveAttribute("aria-expanded", "true");
  await expect(first.locator("pre"), "the JSON loadgen published").toContainText('"pad"');
  for (const width of [1280, 1440, 1920]) {
    await page.setViewportSize({ width, height: 900 });
    await page.waitForTimeout(300);
    await page.screenshot({ path: `test-results/shots/dead-${width}.png` });
  }
  await page.setViewportSize({ width: 1440, height: 900 });

  // Requeue: the row leaves at once; the broker's count follows.
  const firstId = Number((await first.getAttribute("data-testid"))!.replace("dead-row-", ""));
  await first.getByRole("button", { name: `Requeue message ${firstId}` }).click();
  await expect(page.getByTestId(`dead-row-${firstId}`)).toHaveCount(0);
  await expect.poll(() => deadTotal(broker, "dl-0"), { message: "the broker requeued it" }).toBe(total - 1);
  await expect(panel.getByRole("heading", { name: `Dead letters ${total - 1}` }), "the count follows the requeued event").toBeVisible();

  // A failed requeue puts the row back and says so.
  const second = rows.first();
  const secondId = Number((await second.getAttribute("data-testid"))!.replace("dead-row-", ""));
  await page.route("**/dead/*/requeue", (route) =>
    route.fulfill({ status: 500, contentType: "application/json", body: JSON.stringify({ error: { code: "internal", message: "disk full" } }) }),
  );
  await second.getByRole("button", { name: `Requeue message ${secondId}` }).click();
  await expect(page.getByRole("alert").filter({ hasText: `Could not requeue #${secondId}` })).toBeVisible();
  await expect(page.getByTestId(`dead-row-${secondId}`), "rolled back").toBeVisible();
  expect(await deadTotal(broker, "dl-0"), "still dead on the broker").toBe(total - 1);
  await page.unroute("**/dead/*/requeue");

  // A real race: someone else requeues it while our request is on its way.
  // The broker answers 409 not_dead, and the row is right to have left.
  await page.route("**/dead/*/requeue", async (route) => {
    await broker.api("POST", `/v1/queues/dl-0/dead/${secondId}/requeue`);
    await route.continue();
  });
  await page.getByTestId(`dead-row-${secondId}`).getByRole("button", { name: `Requeue message ${secondId}` }).click();
  await expect(page.getByText(`#${secondId} was already requeued`)).toBeVisible();
  await expect(page.getByTestId(`dead-row-${secondId}`)).toHaveCount(0);
  await page.unroute("**/dead/*/requeue");

  // Keyboard: Enter on a requeue button moves focus to the next row's.
  const [a, b] = await rows.evaluateAll((els) => els.slice(0, 2).map((el) => Number(el.getAttribute("data-testid")!.replace("dead-row-", ""))));
  await page.getByRole("button", { name: `Requeue message ${a}`, exact: true }).focus();
  await page.keyboard.press("Enter");
  await expect(page.getByRole("button", { name: `Requeue message ${b}`, exact: true }), "focus stays in the list").toBeFocused();

  expect(errors, "no console errors besides the deliberate 500 and the real 409 (so no CSP violations)").toEqual([]);
});

test("an empty queue explains dead letters, and a new one appears live", async ({ page, broker }) => {
  await broker.api("PUT", "/v1/queues/once", { max_attempts: 1 });
  await page.goto(`${broker.url}#/q/once/dead`);
  const panel = page.getByRole("region", { name: /^Dead letters/ });
  await expect(panel.getByText("No dead letters in once.")).toBeVisible();
  await expect(panel.getByText(/curl .*\/v1\/queues\/once\/dead/)).toBeVisible();
  await page.screenshot({ path: "test-results/shots/dead-empty-1280.png" });

  // One attempt allowed: a single nack kills it, and the row arrives live.
  const { data: pub } = await broker.api<{ id: number }>("POST", "/v1/queues/once/messages", { body: { job: "resize", image: 7 } });
  await broker.api("POST", "/v1/queues/once/receive?consumer=w1&wait=0s");
  await broker.api("POST", `/v1/queues/once/messages/${pub.id}/nack`, { consumer: "w1" });
  const row = page.getByTestId(`dead-row-${pub.id}`);
  await expect(row).toBeVisible();
  await expect(row).toContainText(/nacked on its last attempt\s*1 attempt/);
  await row.getByRole("button", { name: "Body" }).click();
  await expect(row.locator("pre")).toContainText('"resize"');
});
