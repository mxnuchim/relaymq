import { defineConfig, devices } from "@playwright/test";

// End-to-end tests drive the real binary: global-setup builds it with the
// committed bundle embedded, and each test starts its own broker on a free
// port with a scratch data dir (e2e/broker.ts). Nothing is mocked.
export default defineConfig({
  testDir: "e2e",
  globalSetup: "./e2e/global-setup.ts",
  fullyParallel: true,
  workers: 4,
  timeout: 60_000,
  expect: { timeout: 10_000 },
  reporter: [["list"]],
  outputDir: "test-results",
  use: {
    ...devices["Desktop Chrome"],
    viewport: { width: 1440, height: 900 },
    colorScheme: "dark",
    trace: "retain-on-failure",
  },
  // perf.spec.ts runs minutes and is only run by `make perf`.
  testIgnore: process.env.RELAYMQ_PERF ? [] : ["**/perf.spec.ts"],
});
