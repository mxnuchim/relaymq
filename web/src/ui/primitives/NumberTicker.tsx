// Numbers tick instead of jumping: each digit is a 0–9 strip that slides
// (transform only) to its new value. When a number changes faster than
// tickerMaxRate times a second, the tween is dropped and the digits snap,
// so a busy counter never animates a backlog (INTERFACE D-012).
import { useLayoutEffect, useRef } from "react";
import { choreography } from "../../tokens/tokens";
import s from "./NumberTicker.module.css";

const DIGITS = ["0", "1", "2", "3", "4", "5", "6", "7", "8", "9"];

export function formatCount(n: number): string {
  if (Math.abs(n) < 10_000) return n.toLocaleString("en-US");
  if (Math.abs(n) < 1_000_000) return `${(n / 1000).toFixed(n < 100_000 ? 1 : 0)}k`;
  return `${(n / 1_000_000).toFixed(1)}M`;
}

export function NumberTicker({ value, format = formatCount, className }: { value: number; format?: (n: number) => string; className?: string }) {
  const text = format(value);
  const root = useRef<HTMLSpanElement>(null);
  const lastAt = useRef(0);
  // Decide after commit but before the browser recalculates styles: toggling
  // the class here still stops this change from tweening.
  useLayoutEffect(() => {
    const now = performance.now();
    const fast = now - lastAt.current < 1000 / choreography.tickerMaxRate;
    lastAt.current = now;
    root.current?.classList.toggle(s.instant!, fast);
  }, [value]);
  const chars = [...text];
  return (
    <span ref={root} className={[s.ticker, className ?? ""].join(" ")}>
      <span className="sr-only">{text}</span>
      <span aria-hidden="true" style={{ display: "inline-flex" }}>
        {chars.map((ch, i) => {
          // Key from the right, so the units digit stays the units digit
          // when the number gains a digit on the left.
          const key = chars.length - i;
          const d = DIGITS.indexOf(ch);
          if (d === -1)
            return (
              <span key={`s${key}${ch}`} className={s.sep}>
                {ch}
              </span>
            );
          return (
            <span key={`d${key}`} className={s.digit}>
              <span className={s.strip} style={{ transform: `translateY(${-d * 10}%)` }}>
                {DIGITS.map((x) => (
                  <span key={x}>{x}</span>
                ))}
              </span>
            </span>
          );
        })}
      </span>
    </span>
  );
}
