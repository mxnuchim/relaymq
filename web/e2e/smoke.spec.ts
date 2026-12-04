import { test, expect } from "./broker";

test("the binary serves the app, which connects live and shows a published queue", async ({ page, broker }) => {
  const csp: string[] = [];
  page.on("console", (m) => {
    if (m.type() === "error") csp.push(m.text());
  });
  await page.goto(broker.url);
  await expect(page.getByTestId("connection-pill")).toHaveAttribute("data-phase", "live");
  await expect(page.getByRole("heading", { name: "No queues yet" })).toBeVisible();
  await page.screenshot({ path: "test-results/shots/empty-1440.png" });

  await broker.api("POST", "/v1/queues/emails/messages", { body: { to: "ada@example.com" } });
  await expect(page.getByRole("navigation", { name: "Queues" }).getByText("emails")).toBeVisible();
  await page.screenshot({ path: "test-results/shots/one-queue-1440.png" });
  expect(csp, "no console errors (CSP violations included)").toEqual([]);
});
