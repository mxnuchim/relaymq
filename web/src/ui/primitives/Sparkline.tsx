// A 60-second sparkline. One bucket per second; the newest complete second
// is on the right. When a new second lands, the whole drawing is redrawn one
// step to the left and then slides into place (transform only), so the line
// glides rather than jumping a bucket at a time. With reduced motion the
// slide is off and it simply steps.
//
// It draws in a fixed viewBox and stretches to its container's width
// (preserveAspectRatio="none"), with non-scaling strokes, so a card of any
// width gets crisp 1.5px lines without measuring itself.
import s from "./Sparkline.module.css";

export interface SparkLine {
  values: readonly number[];
  color: string;
  /** Shade the area under the line. */
  fill?: boolean;
}

export interface SparkMarks {
  values: readonly number[];
  color: string;
}

export function sparkPath(
  values: readonly number[],
  width: number,
  height: number,
  max: number,
): string {
  const n = values.length;
  if (n === 0) return "";
  const step = n > 1 ? width / (n - 1) : 0;
  const y = (v: number) => height - 2 - (Math.min(v, max) / max) * (height - 4);
  let d = "";
  for (let i = 0; i < n; i++)
    d += `${i === 0 ? "M" : "L"}${(i * step).toFixed(1)} ${y(values[i] ?? 0).toFixed(1)}`;
  return d;
}

export function Sparkline({
  lines,
  marks = [],
  width,
  height,
  tick,
  label,
}: {
  lines: SparkLine[];
  /** Seconds with at least one of something rare (retries, dead letters), drawn as ticks on the baseline. */
  marks?: SparkMarks[];
  width: number;
  height: number;
  /** Changes once per second; restarts the slide. */
  tick: number;
  label: string;
}) {
  const n = lines[0]?.values.length ?? 0;
  const step = n > 1 ? width / (n - 1) : 0;
  let max = 1;
  for (const l of lines) for (const v of l.values) if (v > max) max = v;
  return (
    // The slide runs on an HTML wrapper, not on an SVG <g>: Chrome composites
    // transforms on HTML elements but repaints the whole SVG every frame for
    // a transform on an SVG element.
    <div className={s.frame} role="img" aria-label={label}>
      <div
        key={tick}
        className={s.slide}
        style={{ ["--step" as string]: `${n > 1 ? 100 / (n - 1) : 0}%` }}
      >
        <svg
          className={s.spark}
          width="100%"
          height={height}
          viewBox={`0 0 ${width} ${height}`}
          preserveAspectRatio="none"
          aria-hidden="true"
        >
          <g>
            {lines.map((l, i) => {
              const d = sparkPath(l.values, width, height, max);
              return (
                <g key={i}>
                  {l.fill && (
                    <path
                      d={`${d}L${width} ${height}L0 ${height}Z`}
                      fill={l.color}
                      opacity={0.1}
                    />
                  )}
                  <path
                    d={d}
                    fill="none"
                    stroke={l.color}
                    strokeWidth={1.5}
                    strokeLinejoin="round"
                    strokeLinecap="round"
                    vectorEffect="non-scaling-stroke"
                  />
                </g>
              );
            })}
            {marks.map((m, i) =>
              m.values.map((v, k) =>
                v > 0 ? (
                  <path
                    key={`${i}-${k}`}
                    d={`M${k * step} ${height}V${height - 5}`}
                    stroke={m.color}
                    strokeWidth={2}
                    strokeLinecap="round"
                    vectorEffect="non-scaling-stroke"
                  />
                ) : null,
              ),
            )}
          </g>
        </svg>
      </div>
    </div>
  );
}
