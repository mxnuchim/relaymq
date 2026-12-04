import { useStore } from "../live";
import { href } from "../router";
import { NumberTicker } from "../primitives/NumberTicker";
import { StateGlyph, STATE_LABEL } from "../primitives/StateGlyph";
import type { MsgState } from "../../data/state";
import { StateBar } from "./StateBar";

const rows: MsgState[] = ["ready", "leased", "delayed", "acked", "dead"];
const statKey = { ready: "ready", leased: "leased", delayed: "delayed", acked: "acked", dead: "dead" } as const;

export function QueueCard({ name }: { name: string }) {
  const q = useStore((s) => s.queues.get(name));
  if (!q) return null;
  return (
    <a
      href={href({ name: "queue", queue: name, tab: "messages" })}
      style={{ display: "block", padding: 16, borderRadius: 12, background: "var(--surface)", border: "1px solid var(--border)", textDecoration: "none" }}
    >
      <div style={{ fontFamily: "var(--font-mono)", marginBottom: 12 }}>{name}</div>
      <StateBar stats={q.stats} height={4} />
      <dl style={{ display: "grid", gridTemplateColumns: "repeat(5, 1fr)", gap: 8, margin: "12px 0 0" }}>
        {rows.map((r) => (
          <div key={r}>
            <dt style={{ display: "flex", gap: 6, alignItems: "center", color: "var(--text-muted)", fontSize: 11 }}>
              <StateGlyph state={r} size={10} />
              {STATE_LABEL[r]}
            </dt>
            <dd style={{ margin: "4px 0 0", fontSize: 16 }}>
              <NumberTicker value={q.stats[statKey[r]]} />
            </dd>
          </div>
        ))}
      </dl>
    </a>
  );
}
