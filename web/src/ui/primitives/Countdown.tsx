// A timer that drains: a lease running out, a backoff ending. The bar
// shrinks with one CSS animation per deadline (transform only, linear, from
// the fraction left to zero), so it is smooth without a render per frame.
// With reduced motion it steps once a second instead (INTERFACE D-012).
import { useState, type CSSProperties } from "react";
import { useNow } from "../live";
import { usePrefersReducedMotion } from "../reducedMotion";
import { formatDuration, wholeSeconds } from "../../data/explain";
import s from "./Countdown.module.css";

export function Countdown({ end, total, color, label }: { end: number; total: number; color: string; label: string }) {
  const now = useNow(1000);
  const reduced = usePrefersReducedMotion();
  const left = Math.max(0, end - now);
  const frac = total > 0 ? Math.min(1, left / total) : 0;
  return (
    <div className={s.wrap}>
      <div className={s.track} aria-hidden="true">
        {/* Keyed on the deadline: a new lease restarts the animation. */}
        {reduced ? <div className={s.bar} style={{ transform: `scaleX(${frac})`, background: color }} /> : <Draining key={end} frac={frac} left={left} color={color} />}
      </div>
      <span className={s.text}>
        {label} {left > 0 ? `in ${formatDuration(wholeSeconds(left))}` : "now"}
      </span>
    </div>
  );
}

/**
 * One CSS animation per deadline. Its start point and duration are fixed when
 * it mounts: changing either mid-flight would make the browser recompute the
 * animation's progress, and the bar would jump each second.
 */
function Draining({ frac, left, color }: { frac: number; left: number; color: string }) {
  const [start] = useState(() => ({ frac, left }));
  const style: CSSProperties = { ["--from" as string]: String(start.frac), animationDuration: `${start.left}ms`, background: color };
  return <div className={`${s.bar} ${s.draining}`} style={style} />;
}
