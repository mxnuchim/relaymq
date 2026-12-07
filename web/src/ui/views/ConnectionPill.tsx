// The connection status indicator (INTERFACE D-015). It answers "can I trust
// these numbers right now?" — live, syncing, reconnecting (with a countdown),
// unreachable, or dropped for falling behind — and opens to explain why.
import { useEffect, useRef, useState } from "react";
import { AnimatePresence, m } from "motion/react";
import { client, store, useNow, useStore } from "../live";
import type { Connection } from "../../data/state";
import { Button } from "../primitives/Button";
import { duration, ease, spring } from "../../tokens/tokens";
import { bezier, sec } from "../motion";
import s from "./ConnectionPill.module.css";

export interface ConnView {
  tone: "live" | "busy" | "down";
  label: string;
  detail: string;
  countdown?: number; // seconds
}

/** Words for a connection state. Pure, so the wording is unit-tested. */
export function describeConnection(c: Connection, now: number, everLive: boolean): ConnView {
  const secs = c.retryAt ? Math.max(0, Math.ceil((c.retryAt - now) / 1000)) : undefined;
  switch (c.phase) {
    case "live":
      return { tone: "live", label: "Live", detail: "Connected. Every number on screen is exact as of the last event." };
    case "syncing":
      return { tone: "busy", label: "Syncing", detail: "Stream open; reading every queue so the counts start exact." };
    case "connecting":
      return { tone: "busy", label: "Connecting", detail: "Opening the live event stream." };
    case "reconnecting": {
      const r = c.lastEnd?.reason;
      if (r === "dropped")
        return {
          tone: "busy",
          label: "Catching up",
          detail: "This tab fell more than 1024 events behind, so the broker let it go rather than slow down. Reconnecting and re-reading every queue.",
        };
      if (r === "broker-stopping" || r === "server-stopping")
        return { tone: "busy", label: "Broker restarting", detail: "The broker said it was shutting down. Waiting for it to come back.", countdown: secs };
      if (c.attempt >= 2 || !everLive)
        return {
          tone: "down",
          label: "Unreachable",
          detail: everLive ? "The broker stopped answering. It may have crashed or been killed." : "No broker answered at this address. Is it running?",
          countdown: secs,
        };
      return { tone: "busy", label: "Reconnecting", detail: "The stream broke. Retrying.", countdown: secs };
    }
  }
}

export function ConnectionPill() {
  const conn = useStore((st) => st.conn, []);
  const everLive = useStore((st) => st.conn.liveSince !== undefined, []);
  const now = useNow(conn.retryAt ? 250 : 1000);
  const v = describeConnection(conn, now, everLive);
  const [open, setOpen] = useState(false);
  const wrap = useRef<HTMLDivElement>(null);
  const halo = useRef<HTMLSpanElement>(null);

  // The activity halo pulses when events arrive, at most every 400ms, driven
  // imperatively so a busy stream costs no React renders here.
  useEffect(() => {
    let last = 0;
    return store.onFlush(() => {
      const t = performance.now();
      if (t - last < 400 || !halo.current) return;
      last = t;
      // Reduced motion keeps the pulse but drops the growth: the halo only
      // fades, at a fixed size (INTERFACE D-012: transforms off, opacity kept).
      const still = matchMedia("(prefers-reduced-motion: reduce)").matches;
      halo.current.animate(
        still
          ? [
              { opacity: 0.45, transform: "scale(1.3)" },
              { opacity: 0, transform: "scale(1.3)" },
            ]
          : [
              { opacity: 0.55, transform: "scale(0.6)" },
              { opacity: 0, transform: "scale(1.6)" },
            ],
        { duration: duration.large * 1.5, easing: `cubic-bezier(${ease.enter.join(",")})` },
      );
    });
  }, []);

  useEffect(() => {
    if (!open) return;
    const onDown = (e: PointerEvent) => {
      if (!wrap.current?.contains(e.target as Node)) setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => e.key === "Escape" && setOpen(false);
    document.addEventListener("pointerdown", onDown);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("pointerdown", onDown);
      document.removeEventListener("keydown", onKey);
    };
  }, [open]);

  const counters = useStore((st) => st.counters, []);
  const fmt = (t?: number) => (t ? new Date(t).toLocaleTimeString() : "—");

  return (
    <div className={s.wrap} ref={wrap}>
      <button
        className={[s.pill, v.tone === "down" ? s.warn : ""].join(" ")}
        aria-expanded={open}
        aria-haspopup="dialog"
        aria-label={`Connection: ${v.label}${v.countdown !== undefined ? `, retrying in ${v.countdown} seconds` : ""}`}
        onClick={() => setOpen((o) => !o)}
        data-testid="connection-pill"
        data-phase={conn.phase}
      >
        {v.tone === "busy" ? (
          <span className={s.spinner} aria-hidden="true" />
        ) : (
          <span className={[s.dot, v.tone === "live" ? s.live : s.down].join(" ")} aria-hidden="true">
            <span ref={halo} className={s.halo} />
          </span>
        )}
        <span>{v.label}</span>
        {v.countdown !== undefined && <span className={s.count}>{v.countdown}s</span>}
      </button>
      <AnimatePresence>
        {open && (
          <m.div
            role="dialog"
            aria-label="Connection details"
            className={s.panel}
            initial={{ opacity: 0, y: -6, scale: 0.98 }}
            animate={{ opacity: 1, y: 0, scale: 1, transition: { type: "spring", ...spring.snappy } }}
            exit={{ opacity: 0, y: -4, transition: { duration: sec(duration.micro), ease: bezier(ease.exit) } }}
            style={{ transformOrigin: "top right" }}
          >
            <h3>{v.label}</h3>
            <p>{v.detail}</p>
            <dl className={s.dl}>
              <dt>Live since</dt>
              <dd>{fmt(conn.liveSince)}</dd>
              <dt>Broker started</dt>
              <dd>{conn.startedAt ? new Date(conn.startedAt).toLocaleString() : "—"}</dd>
              {conn.lastEnd && (
                <>
                  <dt>Last disconnect</dt>
                  <dd>
                    {fmt(conn.lastEnd.at)} · {conn.lastEnd.reason}
                  </dd>
                </>
              )}
              <dt>Events received</dt>
              <dd>{counters.received.toLocaleString()}</dd>
              <dt>Skipped (already counted)</dt>
              <dd>{counters.duplicates.toLocaleString()}</dd>
              <dt>Gaps resynced</dt>
              <dd>{counters.gaps.toLocaleString()}</dd>
              <dt>Payloads</dt>
              <dd>{conn.includeBodies ? "included" : "off"}</dd>
            </dl>
            {conn.phase === "reconnecting" && (
              <div style={{ marginTop: 12 }}>
                <Button size="sm" onClick={() => client.retryNow()}>
                  Retry now
                </Button>
              </div>
            )}
          </m.div>
        )}
      </AnimatePresence>
    </div>
  );
}
