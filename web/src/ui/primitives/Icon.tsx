// Hand-drawn 16px icons on a 16-unit grid, 1.5px strokes. Bundled, never
// fetched (local-first). Decorative by default; pass a label to make one
// meaningful to assistive tech.
import type { SVGProps } from "react";

const paths = {
  search: <><circle cx="7" cy="7" r="4.25" /><path d="M10.25 10.25 13.5 13.5" /></>,
  play: <path d="M5 3.5v9l7-4.5-7-4.5Z" fill="currentColor" stroke="none" />,
  stop: <rect x="4" y="4" width="8" height="8" rx="1.5" fill="currentColor" stroke="none" />,
  pause: <><path d="M5.5 4v8" /><path d="M10.5 4v8" /></>,
  x: <><path d="M4 4l8 8" /><path d="M12 4l-8 8" /></>,
  check: <path d="M3.5 8.5l3 3 6-7" />,
  chevronRight: <path d="M6 3.5 10.5 8 6 12.5" />,
  chevronLeft: <path d="M10 3.5 5.5 8 10 12.5" />,
  chevronDown: <path d="M3.5 6 8 10.5 12.5 6" />,
  refresh: <><path d="M12.75 8A4.75 4.75 0 1 1 11.3 4.6" /><path d="M11.75 2v3h-3" /></>,
  copy: <><rect x="5.5" y="5.5" width="7" height="7" rx="1.5" /><path d="M10.5 3.5h-5a2 2 0 0 0-2 2v5" /></>,
  bolt: <path d="M9 1.75 3.75 9H8l-1 5.25L12.25 7H8l1-5.25Z" />,
  eye: <><path d="M1.75 8S4 3.75 8 3.75 14.25 8 14.25 8 12 12.25 8 12.25 1.75 8 1.75 8Z" /><circle cx="8" cy="8" r="1.75" /></>,
  eyeOff: <><path d="M2 2l12 12" /><path d="M6.4 4a6 6 0 0 1 1.6-.25C12 3.75 14.25 8 14.25 8a10 10 0 0 1-1.7 2.2M4.2 5.1C2.6 6.3 1.75 8 1.75 8S4 12.25 8 12.25a6 6 0 0 0 2.4-.5" /></>,
  flask: <><path d="M6 2h4" /><path d="M6.75 2v4L3 12.5a1 1 0 0 0 .9 1.5h8.2a1 1 0 0 0 .9-1.5L9.25 6V2" /><path d="M4.75 10h6.5" /></>,
  queue: <><rect x="2.5" y="3" width="11" height="3" rx="1" /><rect x="2.5" y="7.5" width="11" height="3" rx="1" /><path d="M4.5 13h7" /></>,
  worker: <><circle cx="8" cy="5.5" r="2.5" /><path d="M3.5 13.5c.6-2.3 2.3-3.5 4.5-3.5s3.9 1.2 4.5 3.5" /></>,
  send: <><path d="M2.5 8h9" /><path d="M8.5 4.5 12 8l-3.5 3.5" /></>,
  inbox: <><path d="M2.5 9.5 4 4h8l1.5 5.5V12a1 1 0 0 1-1 1h-9a1 1 0 0 1-1-1V9.5Z" /><path d="M2.5 9.5h3l1 1.5h3l1-1.5h3" /></>,
  skull: <><circle cx="8" cy="8" r="5.75" /><path d="M5.75 5.75l4.5 4.5M10.25 5.75l-4.5 4.5" /></>,
  clock: <><circle cx="8" cy="8" r="5.75" /><path d="M8 4.75V8l2.25 1.5" /></>,
  plug: <><path d="M6 2v3M10 2v3" /><path d="M4.5 5h7v2.5a3.5 3.5 0 0 1-7 0V5Z" /><path d="M8 11v3" /></>,
  info: <><circle cx="8" cy="8" r="5.75" /><path d="M8 7.25V11" /><path d="M8 5h.01" /></>,
  arrowUpRight: <><path d="M5 11 11 5" /><path d="M6 5h5v5" /></>,
  minus: <path d="M4 8h8" />,
  trash: <><path d="M3 4.5h10" /><path d="M6.25 4.5V3h3.5v1.5" /><path d="M4.5 4.5l.6 8.1a1 1 0 0 0 1 .9h3.8a1 1 0 0 0 1-.9l.6-8.1" /></>,
  plus: <><path d="M8 4v8" /><path d="M4 8h8" /></>,
  turtle: <><path d="M3 10.5c0-3 2.2-5 5-5s5 2 5 5H3Z" /><path d="M5 10.5v2M11 10.5v2M13 9l1.5-.5" /></>,
  zap: <path d="M8.5 2 4 9h3.5L7 14l5-7H8.5L8.5 2Z" />,
  undo: <><path d="M4.5 6.5h5a3 3 0 0 1 0 6h-3" /><path d="M6.5 4 4 6.5 6.5 9" /></>,
  keyboard: <><rect x="1.75" y="4" width="12.5" height="8" rx="1.5" /><path d="M4.5 6.75h.01M7 6.75h.01M9.5 6.75h.01M12 6.75h.01M5 9.5h6" /></>,
} as const;

export type IconName = keyof typeof paths;

export function Icon({ name, label, size = 16, ...rest }: { name: IconName; label?: string; size?: number } & SVGProps<SVGSVGElement>) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 16 16"
      fill="none"
      stroke="currentColor"
      strokeWidth={1.5}
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden={label ? undefined : true}
      role={label ? "img" : undefined}
      aria-label={label}
      focusable="false"
      {...rest}
    >
      {paths[name]}
    </svg>
  );
}
