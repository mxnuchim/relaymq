import { useStore, shallowArrayEqual } from "../live";
import { queueNames } from "../../data/selectors";
import { href, useRoute } from "../router";
import { StateGlyph } from "../primitives/StateGlyph";
import { StateBar } from "./StateBar";
import s from "./Rail.module.css";

function RailItem({ name, active }: { name: string; active: boolean }) {
  const q = useStore((st) => st.queues.get(name), [name]);
  if (!q) return null;
  const st = q.stats;
  const waiting = st.ready + st.delayed;
  return (
    <li>
      <a href={href({ name: "queue", queue: name, tab: "messages" })} className={[s.item, active ? s.active : ""].join(" ")} aria-current={active ? "page" : undefined}>
        <span className={s.name}>{name}</span>
        <span className={s.meta}>
          <span title="Waiting (ready + delayed)">{waiting.toLocaleString()}</span>
          {st.dead > 0 && (
            <span className={s.metaDead}>
              <StateGlyph state="dead" size={10} />
              {st.dead.toLocaleString()}
              <span className="sr-only"> dead</span>
            </span>
          )}
        </span>
        <StateBar stats={st} className={s.bar} />
      </a>
    </li>
  );
}

export function Rail() {
  const names = useStore(queueNames, [], shallowArrayEqual);
  const route = useRoute();
  const observed = useStore((st) => st.openedAt, []);
  const phase = useStore((st) => st.conn.phase, []);
  return (
    <nav aria-label="Queues" style={{ display: "contents" }}>
      <div className={s.section}>
        <div className={s.heading}>
          <span>Queues</span>
          <span className="mono">{names.length || ""}</span>
        </div>
        {names.length === 0 ? (
          <p className={s.empty}>{phase === "live" ? "No queues yet." : "Waiting for the broker…"}</p>
        ) : (
          <ul className={s.list}>
            {names.map((n) => (
              <RailItem key={n} name={n} active={route.name === "queue" && route.queue === n} />
            ))}
          </ul>
        )}
      </div>
      <div className={s.foot}>
        <span>
          Watching since <code>{new Date(observed).toLocaleTimeString()}</code>
        </span>
        <span>Message history starts when this tab opened.</span>
      </div>
    </nav>
  );
}
