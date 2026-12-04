// One queue (INTERFACE D-020): its settings, its counts, every message this
// tab has seen, its consumers, and the message inspector.
import { AnimatePresence } from "motion/react";
import { useState } from "react";
import { setShowPayloads, shallowArrayEqual, useNow, useStore } from "../live";
import { href } from "../router";
import { NumberTicker } from "../primitives/NumberTicker";
import { StateGlyph, STATE_HINT, STATE_LABEL, STATE_VAR } from "../primitives/StateGlyph";
import { Icon } from "../primitives/Icon";
import { ago, consumerStatus, isSimulated, messagesByIdDesc, trackedCounts, unseenMessages } from "../../data/selectors";
import { formatClock, formatDuration, lastConsumer, wholeSeconds } from "../../data/explain";
import { MSG_STATES, type MessageTrack, type MsgState, type QueueView } from "../../data/state";
import type { QueueConfig } from "../../data/types";
import { VirtualList } from "../primitives/VirtualList";
import { laneFor } from "../topology/select";
import { StateBar } from "./StateBar";
import { MessageDrawer } from "./MessageDrawer";
import s from "./QueuePage.module.css";

type Filter = MsgState | "all";

function configChips(c: QueueConfig): { label: string; hint: string }[] {
  const off = (v: number) => v < 0;
  return [
    { label: `lease ${formatDuration(c.lease_ms)}`, hint: "How long a consumer has to ack before the message is taken back" },
    { label: `${c.max_attempts} attempts`, hint: "Deliveries before a message is dead-lettered" },
    { label: `backoff ${formatDuration(c.backoff_base_ms)}–${formatDuration(c.backoff_max_ms)}`, hint: "Wait before a retry: doubles each attempt, capped, with jitter" },
    { label: off(c.dedupe_window_ms) ? "no dedupe" : `dedupe ${formatDuration(c.dedupe_window_ms)}`, hint: "How long a dedupe_key is remembered" },
    { label: off(c.retention_ms) ? "acked kept forever" : `acked kept ${formatDuration(c.retention_ms)}`, hint: "How long the broker keeps an acked message" },
  ];
}

function PayloadSwitch() {
  const on = useStore((st) => st.conn.includeBodies, []);
  return (
    <button type="button" role="switch" aria-checked={on} className={s.switch} onClick={() => setShowPayloads(!on)} title="Ask the broker to include message bodies in the live stream">
      <span className={s.switchTrack} aria-hidden="true">
        <span className={s.switchThumb} />
      </span>
      <Icon name={on ? "eye" : "eyeOff"} size={14} />
      Payloads
    </button>
  );
}

function Header({ q }: { q: QueueView }) {
  return (
    <header className={s.header}>
      <div className={s.titleRow}>
        <h1 className={s.title}>{q.name}</h1>
        {q.sync === "resyncing" && <span className={s.badge}>syncing</span>}
        <span className={s.spacer} />
        <PayloadSwitch />
      </div>
      {q.config && (
        <ul className={s.chips} aria-label="Settings">
          {configChips(q.config).map((c) => (
            <li key={c.label} title={c.hint}>
              {c.label}
            </li>
          ))}
        </ul>
      )}
      <StateBar stats={q.stats} height={4} />
      <dl className={s.counts} aria-label="Messages in this queue, as the broker counts them">
        {MSG_STATES.map((k) => (
          <div key={k} title={STATE_HINT[k]}>
            <dt>
              <StateGlyph state={k} size={11} />
              {STATE_LABEL[k]}
            </dt>
            <dd className={k === "dead" && q.stats.dead > 0 ? s.dead : undefined}>
              <NumberTicker value={q.stats[k]} />
            </dd>
          </div>
        ))}
      </dl>
    </header>
  );
}

function ObservedNotice({ q }: { q: QueueView }) {
  const unseen = unseenMessages(q);
  if (unseen === 0) return null;
  return (
    <p className={s.notice} role="note">
      <Icon name="info" size={14} />
      <span>
        This tab has been watching since {formatClock(q.observedSince)}. {unseen.toLocaleString()} {unseen === 1 ? "message has" : "messages have"} not moved since then, so{" "}
        {unseen === 1 ? "it is" : "they are"} in the counts above but not in the list below. {unseen === 1 ? "It appears" : "Each appears"} here the moment something happens to it.
      </span>
    </p>
  );
}

function Detail({ t, now }: { t: MessageTrack; now: number }) {
  if (t.state === "leased" && t.leaseDeadline !== undefined) return <>{t.leaseDeadline > now ? `lease ${formatDuration(wholeSeconds(t.leaseDeadline - now))}` : "lease ran out"}</>;
  if (t.state === "delayed" && t.availableAt !== undefined) return <>{t.availableAt > now ? `ready in ${formatDuration(wholeSeconds(t.availableAt - now))}` : "due now"}</>;
  if (t.state === "dead") return <>{t.cause === "lease_expired" ? "lease ran out" : "nacked"}</>;
  return null;
}

function Row({ t, queue, selected, now, max }: { t: MessageTrack; queue: string; selected: boolean; now: number; max: number | undefined }) {
  return (
    <a href={href({ name: "queue", queue, tab: "messages", message: t.id })} className={[s.row, selected ? s.selected : ""].join(" ")} aria-current={selected ? "true" : undefined}>
      <span className={s.rowState} style={{ color: STATE_VAR[t.state] }}>
        <StateGlyph state={t.state} size={11} />
        <span>{STATE_LABEL[t.state]}</span>
      </span>
      <span className={s.rowId}>#{t.id}</span>
      <span className={s.rowAttempt} title="Attempt">
        {t.attempt}
        {max ? `/${max}` : ""}
      </span>
      {/* Who holds it now; once it has moved on, who held it last (muted). */}
      <span className={[s.rowConsumer, t.consumer ? "" : s.rowConsumerPast].join(" ")}>{lastConsumer(t) ?? ""}</span>
      <span className={s.rowDetail}>
        <Detail t={t} now={now} />
      </span>
      <span className={s.rowAgo}>{ago(t.lastAt, now)}</span>
    </a>
  );
}

function Messages({ q, selected }: { q: QueueView; selected?: number }) {
  const [filter, setFilter] = useState<Filter>("all");
  const now = useNow(1000);
  const counts = trackedCounts(q);
  const items = useStore((st) => {
    const v = st.queues.get(q.name);
    return v ? messagesByIdDesc(v, filter) : [];
  }, [q.name, filter], shallowArrayEqual);
  const filters: Filter[] = ["all", ...MSG_STATES];
  return (
    <section className={s.messages} aria-labelledby="messages-title">
      <div className={s.sectionHead}>
        <h2 id="messages-title" className={s.h2}>
          Messages seen
        </h2>
        <div className={s.filters} role="radiogroup" aria-label="Show messages that are">
          {filters.map((f) => (
            <button key={f} type="button" role="radio" aria-checked={filter === f} className={s.filter} onClick={() => setFilter(f)}>
              {f !== "all" && <StateGlyph state={f} size={10} />}
              {f === "all" ? "All" : STATE_LABEL[f]}
              <span className={s.filterCount}>{counts[f].toLocaleString()}</span>
            </button>
          ))}
        </div>
      </div>
      <div className={s.listHead} aria-hidden="true">
        <span>State</span>
        <span>Message</span>
        <span>Attempt</span>
        <span>Consumer</span>
        <span>Timer</span>
        <span>Last change</span>
      </div>
      <VirtualList
        items={items}
        rowHeight={36}
        getKey={(t) => t.id}
        render={(t) => <Row t={t} queue={q.name} selected={t.id === selected} now={now} max={q.config?.max_attempts} />}
        label={`Messages ${filter === "all" ? "" : `that are ${STATE_LABEL[filter as MsgState].toLowerCase()} `}seen by this tab, newest first`}
        emptyText={filter === "all" ? "Nothing has happened in this queue since this tab opened. Messages appear here the moment they move." : `No ${STATE_LABEL[filter as MsgState].toLowerCase()} messages seen.`}
        className={s.list}
      />
    </section>
  );
}

function Consumers({ q }: { q: QueueView }) {
  const now = useNow(1000);
  const order = laneFor(q, now, Number.MAX_SAFE_INTEGER).consumers;
  return (
    <section className={s.consumers} aria-labelledby="consumers-title">
      <div className={s.sectionHead}>
        <h2 id="consumers-title" className={s.h2}>
          Consumers seen <span className={s.muted}>{order.length}</span>
        </h2>
      </div>
      {order.length === 0 ? (
        <p className={s.empty}>No consumer has received from this queue since this tab opened. The broker keeps no list of consumers; they show up here by what they do.</p>
      ) : (
        <ul className={s.consumerList}>
          {order.map((id) => {
            const c = q.consumers.get(id)!;
            const status = consumerStatus(c, q, now);
            return (
              <li key={id} className={[s.consumer, s[status] ?? ""].join(" ")}>
                <div className={s.consumerHead}>
                  <span className={s.dot} aria-hidden="true" />
                  <span className={s.consumerId}>{id}</span>
                  {isSimulated(id) && <span className={s.sim}>SIM</span>}
                  <span className={s.consumerStatus}>{status === "working" ? `holding ${c.leases.length}` : status}</span>
                </div>
                <div className={s.consumerStats}>
                  <span title="Acked">
                    <StateGlyph state="acked" size={10} /> {c.acked}
                  </span>
                  <span title="Nacked">nack {c.nacked}</span>
                  <span title="Leases that ran out">expired {c.expired}</span>
                  {c.dead > 0 && (
                    <span title="Messages dead-lettered on its watch">
                      <StateGlyph state="dead" size={10} /> {c.dead}
                    </span>
                  )}
                  <span className={s.seen}>{ago(c.lastSeenAt, now)}</span>
                </div>
              </li>
            );
          })}
        </ul>
      )}
    </section>
  );
}

function DeadTabPlaceholder({ q }: { q: QueueView }) {
  return (
    <section className={s.messages}>
      <p className={s.empty}>
        {q.stats.dead.toLocaleString()} dead {q.stats.dead === 1 ? "letter" : "letters"} in {q.name}.
      </p>
    </section>
  );
}

export function QueuePage({ queue, tab, message }: { queue: string; tab: "messages" | "dead"; message?: number }) {
  const q = useStore((st) => st.queues.get(queue), [queue]);
  if (!q)
    return (
      <div className={s.missing}>
        <h1 className={s.title}>{queue}</h1>
        <p>The broker has no queue with this name. It appears the moment something is published to it.</p>
        <a href="#/">Back to the overview</a>
      </div>
    );
  return (
    <div className={s.page}>
      <Header q={q} />
      <ObservedNotice q={q} />
      <nav className={s.tabs} aria-label="Queue sections">
        <a href={href({ name: "queue", queue, tab: "messages" })} aria-current={tab === "messages" ? "page" : undefined}>
          Messages
        </a>
        <a href={href({ name: "queue", queue, tab: "dead" })} aria-current={tab === "dead" ? "page" : undefined}>
          Dead letters <span className={s.tabCount}>{q.stats.dead.toLocaleString()}</span>
        </a>
      </nav>
      <div className={s.body}>
        {tab === "messages" ? <Messages q={q} selected={message} /> : <DeadTabPlaceholder q={q} />}
        <Consumers q={q} />
      </div>
      <AnimatePresence>{message !== undefined && <MessageDrawer key="drawer" queue={queue} id={message} />}</AnimatePresence>
    </div>
  );
}
