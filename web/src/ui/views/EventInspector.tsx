// The raw event stream, for development only. It is imported behind
// import.meta.env.DEV, so a production build contains none of it. Toggle
// with the ` (backtick) key.
import { useMemo, useState } from "react";
import { store, useNow, useStore } from "../live";
import { VirtualList } from "../primitives/VirtualList";
import { Button } from "../primitives/Button";
import type { LoggedEvent } from "../../data/store";
import { EVENT_TYPES, type EventType } from "../../data/types";

const typeColor: Record<EventType, string> = {
  published: "var(--state-ready)",
  received: "var(--state-inflight)",
  lease_extended: "var(--state-inflight)",
  acked: "var(--state-acked)",
  nacked: "var(--state-delayed)",
  lease_expired: "var(--state-delayed)",
  promoted: "var(--state-ready)",
  dead_lettered: "var(--state-dead)",
  requeued: "var(--state-ready)",
  queue_deleted: "var(--text-muted)",
};

export default function EventInspector({ onClose }: { onClose: () => void }) {
  const [paused, setPaused] = useState<LoggedEvent[] | null>(null);
  const [filter, setFilter] = useState("");
  const [type, setType] = useState<EventType | "">("");
  const tick = useNow(250); // re-read the ring four times a second
  const counters = useStore((s) => s.counters, []);

  const live = useMemo(() => {
    void tick;
    return store.log.toArray().reverse();
  }, [tick]);
  const source = paused ?? live;
  const rows = useMemo(() => {
    const f = filter.trim().toLowerCase();
    return source.filter(
      (r) =>
        (!type || r.event.type === type) &&
        (!f || r.event.queue.toLowerCase().includes(f) || String(r.event.message_id) === f || (r.event.consumer ?? "").toLowerCase().includes(f)),
    );
  }, [source, filter, type]);

  return (
    <section
      aria-label="Event inspector (development only)"
      style={{
        position: "fixed",
        left: 0,
        right: 0,
        bottom: 0,
        height: "42vh",
        zIndex: 45,
        background: "var(--surface)",
        borderTop: "1px solid var(--border-strong)",
        display: "flex",
        flexDirection: "column",
        boxShadow: "0 -16px 40px rgba(0,0,0,0.5)",
      }}
    >
      <header style={{ display: "flex", gap: 8, alignItems: "center", padding: "8px 12px", borderBottom: "1px solid var(--border)" }}>
        <strong style={{ fontSize: 12 }}>Event inspector</strong>
        <span style={{ fontSize: 11, color: "var(--text-muted)" }}>dev only · ` to toggle</span>
        <span className="mono" style={{ fontSize: 11, color: "var(--text-muted)", marginLeft: 12 }}>
          received {counters.received} · applied {counters.applied} · skipped {counters.duplicates} · gaps {counters.gaps} · snapshots {counters.snapshots}
        </span>
        <span style={{ flex: 1 }} />
        <input
          aria-label="Filter by queue, message id or consumer"
          placeholder="queue, id or consumer"
          value={filter}
          onChange={(e) => setFilter(e.target.value)}
          style={{ height: 26, padding: "0 8px", borderRadius: 6, border: "1px solid var(--border)", background: "var(--bg)", width: 200 }}
        />
        <select
          aria-label="Filter by event type"
          value={type}
          onChange={(e) => setType(e.target.value as EventType | "")}
          style={{ height: 26, borderRadius: 6, border: "1px solid var(--border)", background: "var(--bg)" }}
        >
          <option value="">all types</option>
          {EVENT_TYPES.map((t) => (
            <option key={t}>{t}</option>
          ))}
        </select>
        <Button size="sm" aria-pressed={paused !== null} onClick={() => setPaused((p) => (p ? null : live))}>
          {paused ? "Resume" : "Pause"}
        </Button>
        <Button size="sm" variant="ghost" onClick={onClose} aria-label="Close the event inspector">
          ×
        </Button>
      </header>
      <VirtualList
        label="Events, newest first"
        items={rows}
        rowHeight={24}
        getKey={(r) => `${r.event.queue}:${r.event.seq}:${r.receivedAt}`}
        emptyText="No events yet."
        className="mono"
        style={{ flex: 1, minHeight: 0 }}
        render={(r) => (
          <div style={{ display: "grid", gridTemplateColumns: "96px 160px 64px 120px 64px 160px 40px 1fr", gap: 8, padding: "0 12px", fontSize: 11, lineHeight: "24px", whiteSpace: "nowrap" }}>
            <span style={{ color: "var(--text-muted)" }}>{new Date(r.event.at).toISOString().slice(11, 23)}</span>
            <span style={{ overflow: "hidden", textOverflow: "ellipsis" }}>{r.event.queue}</span>
            <span style={{ color: "var(--text-muted)" }}>#{r.event.seq}</span>
            <span style={{ color: typeColor[r.event.type] }}>{r.event.type}</span>
            <span>m{r.event.message_id}</span>
            <span style={{ overflow: "hidden", textOverflow: "ellipsis" }}>{r.event.consumer ?? ""}</span>
            <span style={{ color: "var(--text-muted)" }}>a{r.event.attempt}</span>
            <span style={{ color: "var(--text-muted)" }}>{r.event.cause ?? ""}</span>
          </div>
        )}
      />
    </section>
  );
}
