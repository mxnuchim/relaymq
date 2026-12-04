import { describe, expect, it } from "vitest";
import { describeConnection } from "./ConnectionPill";
import type { Connection } from "../../data/state";

const base: Connection = { phase: "live", attempt: 0, includeBodies: false };

describe("describeConnection", () => {
  const now = 10_000;
  const cases: [string, Connection, boolean, { tone: string; label: string; countdown?: number }][] = [
    ["a live stream says Live", base, true, { tone: "live", label: "Live" }],
    ["waiting for the catch-up snapshot says Syncing", { ...base, phase: "syncing" }, true, { tone: "busy", label: "Syncing" }],
    [
      "being dropped says Catching up, with no countdown",
      { ...base, phase: "reconnecting", lastEnd: { reason: "dropped", at: 0 }, retryAt: now + 150 },
      true,
      { tone: "busy", label: "Catching up" },
    ],
    [
      "a broker that said it was stopping says Broker restarting, counting down",
      { ...base, phase: "reconnecting", attempt: 1, lastEnd: { reason: "server-stopping", at: 0 }, retryAt: now + 2000 },
      true,
      { tone: "busy", label: "Broker restarting", countdown: 2 },
    ],
    [
      "one silent failure says Reconnecting, counting down",
      { ...base, phase: "reconnecting", attempt: 1, lastEnd: { reason: "network", at: 0 }, retryAt: now + 1400 },
      true,
      { tone: "busy", label: "Reconnecting", countdown: 2 },
    ],
    [
      "repeated failures say Unreachable",
      { ...base, phase: "reconnecting", attempt: 2, lastEnd: { reason: "network", at: 0 }, retryAt: now + 4000 },
      true,
      { tone: "down", label: "Unreachable", countdown: 4 },
    ],
    [
      "never having connected at all says Unreachable at once",
      { ...base, phase: "reconnecting", attempt: 1, lastEnd: { reason: "network", at: 0 }, retryAt: now + 2000 },
      false,
      { tone: "down", label: "Unreachable", countdown: 2 },
    ],
  ];
  for (const [sentence, conn, everLive, want] of cases) {
    it(sentence, () => {
      const v = describeConnection(conn, now, everLive);
      expect({ tone: v.tone, label: v.label, ...(v.countdown !== undefined ? { countdown: v.countdown } : {}) }, sentence).toEqual(want);
    });
  }
});
