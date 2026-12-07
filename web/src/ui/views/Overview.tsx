// The overview (INTERFACE D-017): totals, the live flow, then every queue.
import { shallowArrayEqual, useStore } from "../live";
import { queueNames, totals } from "../../data/selectors";
import type { MsgState } from "../../data/state";
import { NumberTicker } from "../primitives/NumberTicker";
import { StateGlyph, STATE_HINT, STATE_LABEL } from "../primitives/StateGlyph";
import { Topology } from "../topology/Topology";
import { QueueCard } from "./QueueCard";
import { Leftover } from "./SimPanel";
import { usePrevious, useSimView } from "../sim";
import s from "./Overview.module.css";

const order: MsgState[] = ["ready", "leased", "delayed", "acked", "dead"];

function Totals() {
  const t = useStore(totals, [], (a, b) => a.ready === b.ready && a.leased === b.leased && a.delayed === b.delayed && a.acked === b.acked && a.dead === b.dead);
  return (
    <dl className={s.totals} aria-label="Messages across every queue">
      {order.map((k) => (
        <div key={k} className={s.total} title={STATE_HINT[k]}>
          <dt>
            <StateGlyph state={k} size={12} />
            {STATE_LABEL[k]}
          </dt>
          <dd className={k === "dead" && t.dead > 0 ? s.dead : undefined}>
            <NumberTicker value={t[k]} />
          </dd>
        </div>
      ))}
    </dl>
  );
}

/** A simulation from an earlier visit left work in the sandbox: say so, so it never looks stuck. */
function SimLeftover() {
  const prev = usePrevious();
  const running = useSimView().status !== "idle";
  if (prev.kind !== "closed" || running) return null;
  return <Leftover record={prev.record} />;
}

export function Overview() {
  const names = useStore(queueNames, [], shallowArrayEqual);
  const consumers = useStore((st) => {
    let n = 0;
    for (const q of st.queues.values()) n += q.consumers.size;
    return n;
  }, []);
  return (
    <div className={s.page}>
      <header className={s.header}>
        <h1 className={s.h1}>Overview</h1>
        <p className={s.sub}>
          {names.length} {names.length === 1 ? "queue" : "queues"} · {consumers} {consumers === 1 ? "consumer" : "consumers"} seen
        </p>
      </header>
      <SimLeftover />
      <Totals />
      <Topology />
      <section aria-labelledby="queues-title" className={s.queues}>
        <h2 id="queues-title" className={s.h2}>
          Queues
        </h2>
        <div className={s.grid}>
          {names.map((n, i) => (
            <QueueCard key={n} name={n} index={i} />
          ))}
        </div>
      </section>
    </div>
  );
}
