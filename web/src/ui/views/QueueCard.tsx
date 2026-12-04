// One queue at a glance (INTERFACE D-017): its last minute as a sparkline,
// where its messages are now, and anything this tab cannot vouch for.
import type { CSSProperties } from "react";
import { useNow, useStore } from "../live";
import { href } from "../router";
import { NumberTicker } from "../primitives/NumberTicker";
import { Sparkline } from "../primitives/Sparkline";
import { StateGlyph, STATE_HINT, STATE_LABEL } from "../primitives/StateGlyph";
import { queueRates, seriesWindow, unobservedLeases } from "../../data/selectors";
import type { MsgState, QueueView } from "../../data/state";
import { color } from "../../tokens/tokens";
import { formatRate } from "../topology/Topology";
import { StateBar } from "./StateBar";
import s from "./QueueCard.module.css";

const rows: MsgState[] = ["ready", "leased", "delayed", "acked", "dead"];

function Spark({ q, now }: { q: QueueView; now: number }) {
  const sr = q.series;
  const pub = seriesWindow(sr.published, sr.headSec, now);
  const acked = seriesWindow(sr.acked, sr.headSec, now);
  const retried = seriesWindow(sr.retried, sr.headSec, now);
  const dead = seriesWindow(sr.dead, sr.headSec, now);
  const r = queueRates(q, now);
  return (
    <div className={s.spark}>
      <Sparkline
        width={300}
        height={40}
        tick={Math.floor(now / 1000)}
        label={`${q.name}, last 60 seconds: ${formatRate(r.published)} published, ${formatRate(r.acked)} acked, ${formatRate(r.retried)} retried, ${formatRate(r.dead)} dead-lettered (5-second averages)`}
        lines={[
          { values: pub, color: color.stateReady },
          { values: acked, color: color.stateAcked, fill: true },
        ]}
        marks={[
          { values: retried, color: color.stateDelayed },
          { values: dead, color: color.stateDead },
        ]}
      />
      <div className={s.rates} aria-hidden="true">
        <span>
          <i style={{ background: color.stateReady }} />
          in {formatRate(r.published)}
        </span>
        <span>
          <i style={{ background: color.stateAcked }} />
          acked {formatRate(r.acked)}
        </span>
        {r.retried > 0 && (
          <span>
            <i style={{ background: color.stateDelayed }} />
            retried {formatRate(r.retried)}
          </span>
        )}
        {r.dead > 0 && (
          <span>
            <i style={{ background: color.stateDead }} />
            dead {formatRate(r.dead)}
          </span>
        )}
      </div>
    </div>
  );
}

export function QueueCard({ name, index = 0 }: { name: string; index?: number }) {
  const q = useStore((st) => st.queues.get(name), [name]);
  const now = useNow(1000);
  if (!q) return null;
  const before = unobservedLeases(q);
  // Stagger the first six cards by 30ms; the rest arrive with the sixth (D-012).
  const delay: CSSProperties = { animationDelay: `${Math.min(index, 5) * 30}ms` };
  return (
    <a className={s.card} style={delay} href={href({ name: "queue", queue: name, tab: "messages" })} data-testid={`queue-card-${name}`}>
      <div className={s.head}>
        <span className={s.name}>{name}</span>
        {q.sync === "resyncing" && <span className={s.badge}>syncing</span>}
        <span className={s.consumers}>
          {q.consumers.size} {q.consumers.size === 1 ? "consumer" : "consumers"}
        </span>
      </div>
      <Spark q={q} now={now} />
      <StateBar stats={q.stats} height={4} />
      <dl className={s.stats}>
        {rows.map((r) => (
          <div key={r} title={STATE_HINT[r]}>
            <dt>
              <StateGlyph state={r} size={10} />
              {STATE_LABEL[r]}
            </dt>
            <dd className={r === "dead" && q.stats.dead > 0 ? s.deadValue : undefined}>
              <NumberTicker value={q.stats[r]} />
            </dd>
          </div>
        ))}
      </dl>
      {before > 0 && (
        <p className={s.foot}>
          {before} {before === 1 ? "lease was" : "leases were"} taken before this tab was watching, so {before === 1 ? "its message isn't" : "their messages aren't"} drawn.
        </p>
      )}
    </a>
  );
}
