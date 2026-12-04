// A thin bar showing how a queue's live messages split across states.
// Segments are flex-sized, so a change animates as a cross-fade of widths
// only when the parent re-renders; the bar is 3px tall and paints cheaply.
import type { Stats } from "../../data/types";

const order: [keyof Stats, string][] = [
  ["leased", "var(--state-inflight)"],
  ["ready", "var(--state-ready)"],
  ["delayed", "var(--state-delayed)"],
  ["dead", "var(--state-dead)"],
];

export function StateBar({ stats, className, height = 3 }: { stats: Stats; className?: string; height?: number }) {
  const total = stats.ready + stats.leased + stats.delayed + stats.dead;
  return (
    <div
      className={className}
      aria-hidden="true"
      style={{ height, display: "flex", gap: 1, overflow: "hidden", borderRadius: height, background: "var(--surface-3)" }}
    >
      {total > 0 &&
        order.map(([k, c]) =>
          stats[k] > 0 ? <span key={k} style={{ flexGrow: stats[k], flexBasis: 0, background: c, minWidth: 2 }} /> : null,
        )}
    </div>
  );
}
