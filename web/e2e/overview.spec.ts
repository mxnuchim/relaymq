// The overview and the flow view, against a real broker: the curl.sh
// walkthrough at three widths, real load (particles, then streams), and the
// reduced-motion version. Screenshots go to test-results/shots for review.
import { execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import { expect, type Page } from "@playwright/test";
import { runLoad, test } from "./broker";

const repo = fileURLToPath(new URL("../..", import.meta.url));

/** How many pixels of the flow canvas are not transparent: something is being drawn. */
async function paintedPixels(page: Page): Promise<number> {
  return page.locator("canvas").evaluate((c: HTMLCanvasElement) => {
    const d = c.getContext("2d")!.getImageData(0, 0, c.width, c.height).data;
    let n = 0;
    for (let i = 3; i < d.length; i += 4) if (d[i]! > 0) n++;
    return n;
  });
}

test("the curl.sh walkthrough draws its queue in the flow, at 1280, 1440 and 1920px", async ({ page, broker }) => {
  const errors: string[] = [];
  page.on("console", (m) => m.type() === "error" && errors.push(m.text()));
  await page.goto(broker.url);
  await expect(page.getByTestId("connection-pill")).toHaveAttribute("data-phase", "live");
  const out = execFileSync("bash", ["examples/curl.sh", broker.url], { cwd: repo, encoding: "utf8" });
  const queue = /queue: (demo-\d+)/.exec(out)![1]!;

  const flow = page.getByRole("region", { name: "Flow" });
  await expect(flow.getByRole("group", { name: `Queue ${queue}` }), "a lane for the queue").toBeVisible();
  await expect(flow.getByRole("link", { name: new RegExp(`^${queue}\\s*: `) }), "its queue node").toBeVisible();
  await expect(flow.getByRole("link", { name: /dead letters in/ }), "its dead tray").toBeVisible();

  for (const width of [1280, 1440, 1920]) {
    await page.setViewportSize({ width, height: 900 });
    await page.waitForTimeout(400);
    const panel = (await flow.boundingBox())!;
    expect(panel.x + panel.width, `at ${width}px the flow fits the window`).toBeLessThanOrEqual(width);
    // Every consumer chip sits fully inside the panel: nothing is clipped.
    const chip = (await flow.getByText("worker-4", { exact: true }).boundingBox())!;
    expect(chip.x + chip.width, `at ${width}px the consumer column fits inside the flow`).toBeLessThanOrEqual(panel.x + panel.width);
    await page.screenshot({ path: `test-results/shots/overview-${width}.png` });
  }
  expect(errors, "no console errors (so no CSP violations)").toEqual([]);
});

test("under light load, tokens travel; under heavy load, busy edges become streams with rates", async ({ page, broker }) => {
  await page.goto(broker.url);
  await expect(page.getByTestId("connection-pill")).toHaveAttribute("data-phase", "live");

  const light = runLoad(broker, ["-queues", "2", "-rate", "12", "-consumers", "3", "-nack", "0.15", "-abandon", "0", "-max-attempts", "2", "-for", "6s"]);
  await expect.poll(() => paintedPixels(page), { message: "the canvas draws moving tokens" }).toBeGreaterThan(0);
  await page.waitForTimeout(2500);
  await page.screenshot({ path: "test-results/shots/load-light-1440.png" });
  await light;

  // A durable broker answers each receive and ack after an fsync, so one
  // consumer manages only ~13 messages/s (DECISIONS, "Group commit"). A fleet
  // of 24 per queue keeps up, and the "+N more" row that folds most of them
  // carries well over the stream threshold.
  const heavy = runLoad(broker, ["-prefix", "busy", "-queues", "3", "-rate", "600", "-consumers", "24", "-for", "6s"]);
  await expect(page.getByText(/showing a sample of tokens/), "the panel says tokens are sampled").toBeVisible({ timeout: 8000 });
  await expect(page.locator("[class*=edgeLabel]").first(), "a busy edge carries a rate label").toBeVisible();
  await page.screenshot({ path: "test-results/shots/load-heavy-1440.png" });
  await heavy;
});

test("with reduced motion there are no travelling tokens, and edges show rates instead", async ({ page, broker }) => {
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.goto(broker.url);
  await expect(page.getByTestId("connection-pill")).toHaveAttribute("data-phase", "live");
  const load = runLoad(broker, ["-queues", "1", "-rate", "20", "-consumers", "3", "-for", "5s"]);
  await expect(page.getByText("Reduced motion: rates instead of moving tokens")).toBeVisible();
  await expect(page.locator("[class*=edgeLabel]").first(), "edges carry rates").toBeVisible({ timeout: 8000 });
  await page.waitForTimeout(1500);
  await page.screenshot({ path: "test-results/shots/reduced-motion-1440.png" });
  await load;
});
