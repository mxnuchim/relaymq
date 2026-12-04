// The queue page and the message drawer, against a real broker: run curl.sh,
// open its queue, follow its messages' stories, and jump by ID with the
// keyboard. Screenshots go to test-results/shots for review.
import { execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import { expect } from "@playwright/test";
import { test } from "./broker";

const repo = fileURLToPath(new URL("../..", import.meta.url));

test("curl.sh's queue tells each message's story, and jump-to finds them by ID", async ({ page, broker }) => {
  const errors: string[] = [];
  page.on("console", (m) => m.type() === "error" && errors.push(m.text()));
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(broker.url);
  await expect(page.getByTestId("connection-pill")).toHaveAttribute("data-phase", "live");
  const out = execFileSync("bash", ["examples/curl.sh", broker.url], { cwd: repo, encoding: "utf8" });
  const queue = /queue: (demo-\d+)/.exec(out)![1]!;

  // From the rail to the queue page.
  await page.getByRole("navigation", { name: "Queues" }).getByRole("link", { name: new RegExp(`^${queue}`) }).click();
  await expect(page.getByRole("heading", { level: 1, name: queue })).toBeVisible();
  await expect(page.getByRole("list", { name: "Settings" }), "its settings are shown").toContainText("2 attempts");
  const list = page.getByRole("list", { name: /seen by this tab, newest first/ });
  await expect(list.getByRole("link"), "every message curl.sh published is listed").toHaveCount(5);

  // The state filters narrow the list.
  await page.getByRole("radio", { name: /^Delayed/ }).click();
  await expect(list.getByRole("link"), "only the scheduled message is delayed").toHaveCount(1);
  const scheduled = /\/m\/(\d+)$/.exec((await list.getByRole("link").getAttribute("href"))!)![1]!;
  await page.getByRole("radio", { name: /^All/ }).click();

  // Message 2: nacked twice, dead, requeued, done.
  await list.locator(`a[href$="/m/2"]`).click();
  await expect(page).toHaveURL(new RegExp(`#/q/${queue}/m/2$`));
  const drawer = page.getByTestId("message-drawer");
  await expect(drawer.getByRole("heading", { name: "Message #2" }), "the drawer takes focus").toBeFocused();
  const timeline = drawer.getByRole("list").filter({ has: page.locator("time") });
  await expect(timeline).toContainText(/nacked it after .*It waits .* of backoff, then becomes ready for attempt 2 of 2\./);
  await expect(timeline).toContainText(/its last, so it was moved to dead letters/);
  await expect(timeline).toContainText(/Someone requeued it from dead letters/);
  await expect(timeline).toContainText(/worker-3 acked it/);
  await expect(drawer.getByLabel("Now")).toContainText(/^Done: worker-3 acked it on attempt 1 of 2\./);

  for (const width of [1280, 1440, 1920]) {
    await page.setViewportSize({ width, height: 900 });
    await page.waitForTimeout(400);
    const box = (await drawer.boundingBox())!;
    expect(box.x + box.width, `at ${width}px the drawer fits the window`).toBeLessThanOrEqual(width);
    await page.screenshot({ path: `test-results/shots/queue-drawer-${width}.png` });
  }

  // Escape closes it and returns to the list.
  await page.keyboard.press("Escape");
  await expect(drawer).toHaveCount(0);
  await expect(page).toHaveURL(new RegExp(`#/q/${queue}$`));

  // "/" opens jump-to; a bare ID goes to this queue.
  await page.keyboard.press("/");
  const jump = page.getByRole("dialog", { name: "Jump to a message" });
  await expect(jump).toBeVisible();
  await page.keyboard.type("3");
  await page.keyboard.press("Enter");
  await expect(jump).toBeHidden();
  await expect(drawer.getByRole("heading", { name: "Message #3" })).toBeVisible();
  await expect(drawer, "the abandoned message's silence is explained").toContainText(/ghost did not ack or nack within its 1s lease, so the broker took the message back/);

  // The scheduled message counts down to the moment it becomes ready.
  await page.keyboard.press("Control+k");
  await page.keyboard.type(`${queue}/${scheduled}`);
  await page.keyboard.press("Enter");
  await expect(drawer.getByRole("heading", { name: `Message #${scheduled}` })).toBeVisible();
  await expect(drawer.getByLabel("Now")).toContainText(/ready in \d/);
  await expect(drawer.getByText(/^Ready in \d/), "with a countdown").toBeVisible();
  await page.waitForTimeout(600);
  await page.screenshot({ path: "test-results/shots/queue-countdown-1920.png" });

  // A bad ID says what went wrong without leaving the dialog.
  await page.keyboard.press("Control+k");
  await page.keyboard.type("nope/1");
  await page.keyboard.press("Enter");
  await expect(jump).toContainText('There is no queue called "nope".');
  await page.waitForTimeout(300);
  await page.screenshot({ path: "test-results/shots/jump-error-1920.png" });
  await page.keyboard.press("Escape");
  await expect(jump).toBeHidden();
  await expect(drawer, "Escape in the dialog does not also close the drawer").toBeVisible();

  // Keyboard only: tab into the list and open a row with Enter.
  await page.keyboard.press("Escape");
  await list.locator(`a[href$="/m/1"]`).focus();
  await page.keyboard.press("Enter");
  await expect(drawer.getByRole("heading", { name: "Message #1" })).toBeVisible();
  await expect(drawer).toContainText(/worker-1 asked for more time/);

  // A queue that does not exist says so.
  await page.goto(`${broker.url}#/q/no-such-queue`);
  await expect(page.getByText("The broker has no queue with this name.")).toBeVisible();

  expect(errors, "no console errors").toEqual([]);
});
