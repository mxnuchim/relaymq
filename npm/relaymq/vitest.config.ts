import { defineConfig } from "vitest/config";

export default defineConfig({
  test: {
    include: ["test/**/*.test.ts"],
    globalSetup: ["test/build-broker.ts"],
    // Every test talks to a real broker; a few wait on leases and backoffs.
    testTimeout: 20_000,
  },
});
