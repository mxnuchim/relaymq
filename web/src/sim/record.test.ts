import { describe, expect, it } from "vitest";
import { classify, clearRecord, readRecord, RECORD_KEY, writeRecord, type SimRecord } from "./record";

class MemoryStorage {
  map = new Map<string, string>();
  getItem = (k: string) => this.map.get(k) ?? null;
  setItem = (k: string, v: string) => void this.map.set(k, v);
  removeItem = (k: string) => void this.map.delete(k);
}

const run = (over: Partial<SimRecord> = {}): SimRecord => ({ tab: "other", queue: "sandbox", startedAt: 1_000, beatAt: 10_000, ...over });

describe("the record of a simulation", () => {
  it("round-trips through storage, and clears", () => {
    const st = new MemoryStorage();
    writeRecord(st, run({ closedAt: 11_000, returned: 3 }));
    expect(readRecord(st)).toEqual(run({ closedAt: 11_000, returned: 3 }));
    clearRecord(st);
    expect(readRecord(st)).toBeUndefined();
  });

  it("treats a malformed value as no record at all", () => {
    const st = new MemoryStorage();
    st.setItem(RECORD_KEY, "{not json");
    expect(readRecord(st)).toBeUndefined();
    st.setItem(RECORD_KEY, JSON.stringify({ tab: 1 }));
    expect(readRecord(st)).toBeUndefined();
  });

  it("does not throw when storage does (private mode, full quota)", () => {
    const broken = {
      getItem: () => {
        throw new Error("denied");
      },
      setItem: () => {
        throw new Error("quota");
      },
      removeItem: () => {
        throw new Error("denied");
      },
    };
    expect(readRecord(broken)).toBeUndefined();
    expect(() => writeRecord(broken, run())).not.toThrow();
    expect(() => clearRecord(broken)).not.toThrow();
  });
});

describe("what a page load makes of it", () => {
  it("says nothing when there is no record", () => {
    expect(classify(undefined, "me", 10_000)).toEqual({ kind: "none" });
  });

  it("says nothing about this tab's own run", () => {
    expect(classify(run({ tab: "me" }), "me", 10_500).kind).toBe("none");
  });

  it("sees a run in another tab while its heartbeat is fresh", () => {
    expect(classify(run(), "me", 14_000).kind).toBe("elsewhere");
  });

  it("takes a run whose heartbeat stopped as ended, even without a goodbye", () => {
    expect(classify(run(), "me", 16_000).kind).toBe("closed");
  });

  it("takes a run whose tab said goodbye as ended at once", () => {
    expect(classify(run({ closedAt: 10_100, returned: 2 }), "me", 10_200)).toEqual({
      kind: "closed",
      record: run({ closedAt: 10_100, returned: 2 }),
    });
  });
});
