// The dead-letters tab (INTERFACE D-023): the broker's own listing, paged,
// kept current by live events, with bodies on demand and optimistic requeue.
import { AnimatePresence, m } from "motion/react";
import { useCallback, useEffect, useId, useLayoutEffect, useReducer, useRef, useState } from "react";
import { api, ApiError } from "../../data/api";
import { bodyQueryFor, causeLabel, deadReducer, DEAD_PAGE_SIZE, emptyDeadList, type DeadList, type DeadRow } from "../../data/dead";
import { formatClock } from "../../data/explain";
import { ago } from "../../data/selectors";
import type { QueueView } from "../../data/state";
import { duration } from "../../tokens/tokens";
import { store, useNow, useStore } from "../live";
import { sec } from "../motion";
import { href } from "../router";
import { announce } from "../primitives/announce";
import { Button } from "../primitives/Button";
import { CopyCommand } from "../primitives/CopyCommand";
import { Icon } from "../primitives/Icon";
import { StateGlyph } from "../primitives/StateGlyph";
import { toast } from "../primitives/toast";
import s from "./DeadLetters.module.css";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

/** The list, its loading, and the actions on it, for one queue. */
function useDeadLetters(queue: string) {
  const [state, dispatch] = useReducer(deadReducer, undefined, emptyDeadList);
  // A new stream (a reconnect, a broker restart) may have missed events, so
  // the list starts over from the broker's listing.
  const liveSince = useStore((st) => st.conn.liveSince, []);
  const alive = useRef(new AbortController());

  const load = useCallback(
    async (after?: number) => {
      dispatch({ type: "loading" });
      try {
        const page = await api.dead(queue, { limit: DEAD_PAGE_SIZE, after }, alive.current.signal);
        dispatch({ type: "page", page });
      } catch (e) {
        if (!alive.current.signal.aborted) dispatch({ type: "failed", message: message(e) });
      }
    },
    [queue],
  );

  useEffect(() => {
    alive.current = new AbortController();
    dispatch({ type: "reset" });
    void load();
    return () => alive.current.abort();
  }, [load, liveSince]);

  // Live: new dead letters appear and requeued ones leave, whoever did it.
  useEffect(
    () =>
      store.onFlush(({ events }) => {
        for (const event of events)
          if (event.queue === queue && (event.type === "dead_lettered" || event.type === "requeued")) dispatch({ type: "event", event });
      }),
    [queue],
  );

  const requeue = useCallback(
    async (id: number) => {
      dispatch({ type: "requeue", id });
      try {
        await api.requeue(queue, id);
        dispatch({ type: "requeue-done", id });
        announce(`requeued:${queue}`, (n) => (n === 1 ? `Requeued message ${id}` : `Requeued ${n} messages`));
      } catch (e) {
        if (e instanceof ApiError && (e.code === "not_dead" || e.status === 404)) {
          // Not dead any more: someone else requeued it, or the queue is
          // gone. Either way the row was right to leave.
          dispatch({ type: "requeue-done", id });
          toast({ tone: "info", icon: "info", title: `#${id} was already requeued`, body: "It left dead letters before this request arrived, so there was nothing to do." });
          return;
        }
        dispatch({ type: "requeue-failed", id });
        toast({ tone: "error", icon: "undo", title: `Could not requeue #${id}`, body: `${message(e)}. It is back in the list, still dead.` }, 8000);
      }
    },
    [queue],
  );

  const loadBody = useCallback(
    async (id: number, st: DeadList) => {
      if (st.bodies.has(id) || st.bodiesLoading.has(id)) return;
      dispatch({ type: "bodies-loading", ids: [id] });
      try {
        const page = await api.dead(queue, { ...bodyQueryFor(id), includeBodies: true }, alive.current.signal);
        dispatch({ type: "bodies", messages: page.messages, asked: [id] });
      } catch (e) {
        dispatch({ type: "bodies-failed", ids: [id] });
        if (!alive.current.signal.aborted) toast({ tone: "error", title: `Could not load the body of #${id}`, body: message(e) });
      }
    },
    [queue],
  );

  return { state, load, requeue, loadBody };
}

function Body({ id, st }: { id: number; st: DeadList }) {
  if (st.bodiesLoading.has(id)) return <p className={s.bodyNote}>Loading the body…</p>;
  if (!st.bodies.has(id)) return null;
  const body = st.bodies.get(id);
  if (body === undefined) return <p className={s.bodyNote}>The broker has no body for this message.</p>;
  return <pre className={s.body}>{JSON.stringify(body, null, 2)}</pre>;
}

function Row({
  row,
  queue,
  st,
  open,
  now,
  onToggle,
  onRequeue,
}: {
  row: DeadRow;
  queue: string;
  st: DeadList;
  open: boolean;
  now: number;
  onToggle: () => void;
  onRequeue: () => void;
}) {
  const bodyId = useId();
  return (
    <m.li
      layout="position"
      className={s.row}
      initial={{ opacity: 0, y: -6 }}
      animate={{ opacity: 1, y: 0 }}
      // Requeued rows leave rightward, toward "ready" in the flow view.
      exit={{ opacity: 0, x: 32, transition: { duration: sec(duration.medium * (2 / 3)) } }}
      transition={{ duration: sec(duration.small) }}
      data-testid={`dead-row-${row.id}`}
    >
      <div className={s.line}>
        <StateGlyph state="dead" size={12} />
        <a className={s.id} href={href({ name: "queue", queue, tab: "messages", message: row.id })} title="What this tab saw happen to it">
          #{row.id}
        </a>
        <span className={s.cause}>{causeLabel(row.cause)}</span>
        <span className={s.attempts}>
          {row.attempts} {row.attempts === 1 ? "attempt" : "attempts"}
        </span>
        <span className={s.dedupe} title={row.dedupeKey ? "Dedupe key" : undefined}>
          {row.dedupeKey ?? ""}
        </span>
        <time className={s.since} dateTime={new Date(row.deadSince).toISOString()} title={`Dead since ${formatClock(row.deadSince)}`}>
          {ago(row.deadSince, now)}
        </time>
        <Button size="sm" variant="ghost" aria-expanded={open} aria-controls={bodyId} onClick={onToggle}>
          <Icon name={open ? "chevronDown" : "chevronRight"} size={12} /> Body
        </Button>
        <Button size="sm" onClick={onRequeue} data-requeue={row.id} aria-label={`Requeue message ${row.id}`}>
          <Icon name="undo" size={13} /> Requeue
        </Button>
      </div>
      <div id={bodyId} hidden={!open} className={s.bodyWrap}>
        {open && <Body id={row.id} st={st} />}
      </div>
    </m.li>
  );
}

function Skeleton() {
  return (
    <ul className={s.list} aria-hidden="true">
      {[0, 1, 2].map((i) => (
        <li key={i} className={s.skeleton} style={{ animationDelay: `${i * 120}ms` }} />
      ))}
    </ul>
  );
}

export function DeadLetters({ q }: { q: QueueView }) {
  const { state: st, load, requeue, loadBody } = useDeadLetters(q.name);
  const [open, setOpen] = useState<ReadonlySet<number>>(new Set());
  const now = useNow(1000);
  const list = useRef<HTMLUListElement>(null);
  const focusAfter = useRef<number | "heading" | null>(null);

  const toggle = (id: number) => {
    const next = new Set(open);
    if (next.has(id)) next.delete(id);
    else {
      next.add(id);
      void loadBody(id, st);
    }
    setOpen(next);
  };

  const onRequeue = (row: DeadRow) => {
    // Keyboard users keep their place: focus moves to the next row's
    // requeue button (or the previous one, or the heading).
    if (document.activeElement?.closest(`[data-requeue="${row.id}"]`)) {
      const i = st.rows.findIndex((r) => r.id === row.id);
      const neighbour = st.rows[i + 1] ?? st.rows[i - 1];
      focusAfter.current = neighbour ? neighbour.id : "heading";
    }
    void requeue(row.id);
  };

  useLayoutEffect(() => {
    const target = focusAfter.current;
    if (target === null) return;
    focusAfter.current = null;
    if (target === "heading") document.getElementById("dead-title")?.focus();
    else list.current?.querySelector<HTMLButtonElement>(`[data-requeue="${target}"]`)?.focus();
  }, [st.rows]);

  const max = q.config?.max_attempts;
  const total = q.stats.dead;

  return (
    <section className={s.panel} aria-labelledby="dead-title" aria-busy={st.loading}>
      <div className={s.head}>
        <h2 id="dead-title" className={s.h2} tabIndex={-1}>
          Dead letters <span className={[s.count, total === 0 ? s.countZero : ""].join(" ")}>{total.toLocaleString()}</span>
        </h2>
        <p className={s.sub}>
          A message lands here when {max === 1 ? "its only attempt" : max ? `all ${max} attempts` : "its last attempt"} failed. Requeue puts it back as ready, with its attempts starting over.
        </p>
      </div>

      {!st.loaded && st.error ? (
        <div className={s.state} role="alert">
          <p>Could not load the dead letters: {st.error}</p>
          <Button size="sm" onClick={() => void load()}>
            <Icon name="refresh" size={13} /> Try again
          </Button>
        </div>
      ) : !st.loaded ? (
        <Skeleton />
      ) : st.rows.length === 0 && st.requeuing.size === 0 ? (
        <div className={s.state}>
          <span className={s.emptyIcon} aria-hidden="true">
            <Icon name="check" size={18} />
          </span>
          <p className={s.emptyTitle}>No dead letters in {q.name}.</p>
          <p>When a message fails every attempt, it waits here instead of being retried forever. The same list from a terminal:</p>
          <CopyCommand command={`curl ${location.origin}/v1/queues/${encodeURIComponent(q.name)}/dead`} />
        </div>
      ) : (
        <>
          <ul className={s.list} ref={list} aria-label={`Dead letters in ${q.name}, oldest first`}>
            {/* Not mode="popLayout": it injects a <style> element, which the
                page's CSP (style-src 'self') blocks, and the exit then never
                finishes (LEARNINGS 2026-12-04). The default mode lets a row
                leave first; then the rows below close the gap with layout
                (transform) animation. */}
            <AnimatePresence initial={false}>
              {st.rows.map((row) => (
                <Row key={row.id} row={row} queue={q.name} st={st} open={open.has(row.id)} now={now} onToggle={() => toggle(row.id)} onRequeue={() => onRequeue(row)} />
              ))}
            </AnimatePresence>
          </ul>
          <div className={s.foot}>
            <span className={s.showing}>
              Showing {st.rows.length.toLocaleString()} of {total.toLocaleString()}
            </span>
            {st.error && (
              <span className={s.footError} role="alert">
                Could not load more: {st.error}
              </span>
            )}
            {st.nextAfter !== undefined && (
              <Button size="sm" onClick={() => void load(st.nextAfter)} disabled={st.loading}>
                {st.loading ? "Loading…" : `Load ${DEAD_PAGE_SIZE} more`}
              </Button>
            )}
          </div>
        </>
      )}
    </section>
  );
}
