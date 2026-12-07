// A labelled range input. The value is always written out next to the
// label, so the track's position is never the only way to read it, and
// aria-valuetext says it in words ("40 messages a second", not "40").
import { useId, type CSSProperties } from "react";
import s from "./Slider.module.css";

interface Props {
  label: string;
  value: number;
  onChange: (v: number) => void;
  format: (v: number) => string;
  /** The value in words, for assistive tech. Defaults to format(). */
  describe?: (v: number) => string;
  hint?: string;
  min?: number;
  max?: number;
  step?: number;
  /** Uneven positions (a roughly logarithmic scale): the thumb moves between these values. */
  stops?: readonly number[];
  disabled?: boolean;
}

function nearest(stops: readonly number[], v: number): number {
  let best = 0;
  for (let i = 1; i < stops.length; i++) if (Math.abs(stops[i]! - v) < Math.abs(stops[best]! - v)) best = i;
  return best;
}

export function Slider({ label, value, onChange, format, describe, hint, min = 0, max = 100, step = 1, stops, disabled }: Props) {
  const id = useId();
  const pos = stops ? nearest(stops, value) : value;
  const lo = stops ? 0 : min;
  const hi = stops ? stops.length - 1 : max;
  const fill = hi > lo ? ((pos - lo) / (hi - lo)) * 100 : 0;
  return (
    <div className={s.field}>
      <div className={s.row}>
        <label htmlFor={id} className={s.label}>
          {label}
        </label>
        <output htmlFor={id} className={s.value}>
          {format(value)}
        </output>
      </div>
      <input
        id={id}
        type="range"
        className={s.range}
        min={lo}
        max={hi}
        step={stops ? 1 : step}
        value={pos}
        disabled={disabled}
        onChange={(e) => {
          const n = Number(e.target.value);
          onChange(stops ? stops[n]! : n);
        }}
        aria-valuetext={(describe ?? format)(value)}
        aria-describedby={hint ? `${id}-hint` : undefined}
        style={{ "--fill": `${fill}%` } as CSSProperties}
      />
      {hint && (
        <p id={`${id}-hint`} className={s.hint}>
          {hint}
        </p>
      )}
    </div>
  );
}
