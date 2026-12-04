// The performance budgets, measured (never assumed): `make perf`.
//
//   - frames: 60fps at >= 2,000 events/s, read from requestAnimationFrame
//     deltas in the page while tools/loadgen drives a durable broker;
//   - events/s: counted by the broker, from the growth of every queue's seq;
//   - memory: JS heap after a forced GC, sampled through a soak; it must
//     stay flat (every buffer in the data layer has a cap);
//   - first paint: from the Performance API.
//
// Durations come from the environment so a quick check and the full budget
// run share one script:
//   RELAYMQ_PERF_SECONDS (default 60)  the frame-rate run
//   RELAYMQ_SOAK_MINUTES (default 10)  the memory soak
// Results are printed and written to test-results/perf-*.json.
import { writeFileSync, mkdirSync } from "node:fs";
import { expect, type Page } from "@playwright/test";
import { runLoad, test, type Broker } from "./broker";

const PERF_SECONDS = Number(process.env.RELAYMQ_PERF_SECONDS ?? 60);
const SOAK_MINUTES = Number(process.env.RELAYMQ_SOAK_MINUTES ?? 10);
const LOAD = ["-queues", "4", "-rate", "800", "-consumers", "24"];

async function totalSeq(broker: Broker): Promise<number> {
  const { data } = await broker.api<{ queues: { seq: number }[] }>("GET", "/v1/queues");
  return data.queues.reduce((n, q) => n + q.seq, 0);
}

/** Starts recording frame deltas in the page. */
async function startFrames(page: Page): Promise<void> {
  await page.evaluate(() => {
    const w = window as unknown as { __frames: number[]; __stop: boolean };
    w.__frames = [];
    w.__stop = false;
    let last = performance.now();
    const tick = (t: number) => {
      w.__frames.push(t - last);
      last = t;
      if (!w.__stop) requestAnimationFrame(tick);
    };
    requestAnimationFrame(tick);
  });
}

async function stopFrames(page: Page): Promise<number[]> {
  return page.evaluate(() => {
    const w = window as unknown as { __frames: number[]; __stop: boolean };
    w.__stop = true;
    return w.__frames.slice(1);
  });
}

function summarise(deltas: number[]) {
  const sorted = [...deltas].sort((a, b) => a - b);
  const total = deltas.reduce((a, b) => a + b, 0);
  const pct = (p: number) => sorted[Math.min(sorted.length - 1, Math.floor(p * sorted.length))] ?? 0;
  return {
    frames: deltas.length,
    fps: Math.round((deltas.length / total) * 1000 * 10) / 10,
    p50Ms: Math.round(pct(0.5) * 10) / 10,
    p95Ms: Math.round(pct(0.95) * 10) / 10,
    p99Ms: Math.round(pct(0.99) * 10) / 10,
    worstMs: Math.round((sorted.at(-1) ?? 0) * 10) / 10,
    over33Ms: deltas.filter((d) => d > 33.4).length,
  };
}

function record(name: string, result: object): void {
  mkdirSync("test-results", { recursive: true });
  writeFileSync(`test-results/perf-${name}.json`, JSON.stringify(result, null, 2));
  console.log(`perf ${name}:`, JSON.stringify(result));
}

test(`frame rate at >= 2,000 events/s for ${PERF_SECONDS}s`, async ({ page, broker }) => {
  test.setTimeout((PERF_SECONDS + 60) * 1000);
  await page.goto(broker.url);
  const paint = await page.evaluate(() => performance.getEntriesByType("paint").map((e) => ({ name: e.name, ms: Math.round(e.startTime) })));
  await expect(page.getByTestId("connection-pill")).toHaveAttribute("data-phase", "live");

  const load = runLoad(broker, [...LOAD, "-for", `${PERF_SECONDS + 8}s`]);
  // Let the load and the page reach a steady state before measuring.
  await page.waitForTimeout(5000);
  // Where the main thread's time goes, from Chrome's own counters.
  const cdp = await page.context().newCDPSession(page);
  await cdp.send("Performance.enable");
  const metrics = async () => Object.fromEntries((await cdp.send("Performance.getMetrics")).metrics.map((m) => [m.name, m.value]));
  // RELAYMQ_PERF_PROFILE=1 also records a CPU profile of the measured
  // window and prints the hottest functions by self time.
  const profiling = process.env.RELAYMQ_PERF_PROFILE === "1";
  if (profiling) {
    await cdp.send("Profiler.enable");
    await cdp.send("Profiler.setSamplingInterval", { interval: 200 });
    await cdp.send("Profiler.start");
  }
  const seq0 = await totalSeq(broker);
  const m0 = await metrics();
  const t0 = Date.now();
  await startFrames(page);
  await page.waitForTimeout(PERF_SECONDS * 1000);
  const deltas = await stopFrames(page);
  const elapsed = (Date.now() - t0) / 1000;
  const m1 = await metrics();
  if (profiling) {
    const { profile } = await cdp.send("Profiler.stop");
    writeFileSync("test-results/perf.cpuprofile", JSON.stringify(profile));
    const self = new Map<string, number>();
    const dt = profile.timeDeltas ?? [];
    const byId = new Map(profile.nodes.map((n) => [n.id, n]));
    (profile.samples ?? []).forEach((id, i) => {
      const n = byId.get(id)!;
      const f = n.callFrame;
      const key = `${f.functionName || "(anonymous)"} ${f.url.split("/").pop()}:${f.lineNumber + 1}:${f.columnNumber + 1}`;
      self.set(key, (self.get(key) ?? 0) + (dt[i] ?? 0) / 1000);
    });
    const top = [...self].sort((a, b) => b[1] - a[1]).slice(0, 25);
    console.log("hottest (ms self):\n" + top.map(([k, v]) => `${Math.round(v).toString().padStart(6)}  ${k}`).join("\n"));
  }
  const eventsPerSec = ((await totalSeq(broker)) - seq0) / elapsed;
  await load;

  // Milliseconds of main-thread work per second of wall time.
  const per = (k: string) => Math.round((((m1[k] ?? 0) - (m0[k] ?? 0)) / elapsed) * 1000);
  const mainThread = { scriptMsPerSec: per("ScriptDuration"), styleMsPerSec: per("RecalcStyleDuration"), layoutMsPerSec: per("LayoutDuration"), taskMsPerSec: per("TaskDuration") };
  const result = { seconds: PERF_SECONDS, eventsPerSec: Math.round(eventsPerSec), paint, mainThread, ...summarise(deltas) };
  record("frames", result);
  expect(eventsPerSec, "the load reached the budget's event rate").toBeGreaterThanOrEqual(2000);
  expect(result.fps, "frames per second").toBeGreaterThanOrEqual(55);
});

test(`memory stays flat over a ${SOAK_MINUTES}-minute soak`, async ({ page, broker }) => {
  test.setTimeout((SOAK_MINUTES * 60 + 90) * 1000);
  await page.goto(broker.url);
  await expect(page.getByTestId("connection-pill")).toHaveAttribute("data-phase", "live");
  const cdp = await page.context().newCDPSession(page);
  const heap = async () => {
    await cdp.send("HeapProfiler.collectGarbage");
    const { usedSize } = await cdp.send("Runtime.getHeapUsage");
    return Math.round((usedSize / 1024 / 1024) * 10) / 10;
  };

  const load = runLoad(broker, [...LOAD, "-for", `${SOAK_MINUTES * 60 + 10}s`]);
  const samples: { atSec: number; mb: number }[] = [];
  const start = Date.now();
  const every = Math.max(10, Math.round((SOAK_MINUTES * 60) / 30)) * 1000;
  while (Date.now() - start < SOAK_MINUTES * 60_000) {
    await page.waitForTimeout(every);
    samples.push({ atSec: Math.round((Date.now() - start) / 1000), mb: await heap() });
  }
  await load;

  // Flat: the second half of the run grows no more than 10% over the
  // first half's peak. The first half includes warm-up (pools, caps filling).
  const half = Math.floor(samples.length / 2);
  const firstPeak = Math.max(...samples.slice(0, half).map((s) => s.mb));
  const secondPeak = Math.max(...samples.slice(half).map((s) => s.mb));
  record("memory", { minutes: SOAK_MINUTES, firstHalfPeakMB: firstPeak, secondHalfPeakMB: secondPeak, samples });
  expect(secondPeak, "heap in the second half of the soak (MB)").toBeLessThanOrEqual(firstPeak * 1.1);
});
