// Colour is never the only signal for state (INTERFACE D-011, D-014): each
// state has its own shape, so the glyph reads in greyscale and to people who
// cannot tell the colours apart.
//
//   ready ○ hollow · leased ◐ half · delayed ◷ clock · acked ✓ · dead ✕
import type { MsgState } from "../../data/state";

export const STATE_LABEL: Record<MsgState, string> = {
  ready: "Ready",
  leased: "Leased",
  delayed: "Delayed",
  acked: "Acked",
  dead: "Dead",
};

export const STATE_HINT: Record<MsgState, string> = {
  ready: "Waiting in the queue for a consumer",
  leased: "Held by a consumer, which must ack before its lease runs out",
  delayed: "Waiting on a timer: a publish delay or retry backoff",
  acked: "Done: a consumer finished it",
  dead: "Out of attempts: parked in dead letters",
};

export const STATE_VAR: Record<MsgState, string> = {
  ready: "var(--state-ready)",
  leased: "var(--state-inflight)",
  delayed: "var(--state-delayed)",
  acked: "var(--state-acked)",
  dead: "var(--state-dead)",
};

export function StateGlyph({ state, size = 12, label }: { state: MsgState; size?: number; label?: boolean }) {
  const c = STATE_VAR[state];
  const shape = (() => {
    switch (state) {
      case "ready":
        return <circle cx="6" cy="6" r="4.25" fill="none" stroke={c} strokeWidth="1.5" />;
      case "leased":
        return (
          <>
            <circle cx="6" cy="6" r="4.25" fill="none" stroke={c} strokeWidth="1.5" />
            <path d="M6 1.75a4.25 4.25 0 0 1 0 8.5Z" fill={c} />
          </>
        );
      case "delayed":
        return (
          <>
            <circle cx="6" cy="6" r="4.25" fill="none" stroke={c} strokeWidth="1.5" />
            <path d="M6 3.75V6l1.6 1.1" fill="none" stroke={c} strokeWidth="1.3" strokeLinecap="round" />
          </>
        );
      case "acked":
        return <path d="M2.25 6.25 4.75 8.75 9.75 3.25" fill="none" stroke={c} strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" />;
      case "dead":
        return <path d="M2.75 2.75l6.5 6.5M9.25 2.75l-6.5 6.5" fill="none" stroke={c} strokeWidth="1.75" strokeLinecap="round" />;
    }
  })();
  return (
    <svg width={size} height={size} viewBox="0 0 12 12" role={label ? "img" : undefined} aria-label={label ? STATE_LABEL[state] : undefined} aria-hidden={label ? undefined : true} style={{ flex: "none" }}>
      {shape}
    </svg>
  );
}
