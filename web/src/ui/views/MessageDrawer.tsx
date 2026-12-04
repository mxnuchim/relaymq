// The message inspector (INTERFACE D-006, D-007): everything this tab has
// seen happen to one message, each step explained in plain English.
import { useEffect, useRef } from "react";
import { m } from "motion/react";
import { setShowPayloads, useNow, useStore } from "../live";
import { href, navigate } from "../router";
import { Button } from "../primitives/Button";
import { Countdown } from "../primitives/Countdown";
import { Icon } from "../primitives/Icon";
import { StateGlyph, STATE_LABEL, STATE_VAR } from "../primitives/StateGlyph";
import { explainNow, explainStep, formatClock, formatDuration, stepLabel } from "../../data/explain";
import type { MessageTrack, MsgState, Step } from "../../data/state";
import { MAX_STEPS } from "../../data/state";
import type { QueueConfig } from "../../data/types";
import { duration, spring } from "../../tokens/tokens";
import { sec } from "../motion";
import s from "./MessageDrawer.module.css";

/** The state a step left the message in, for its glyph. */
export function stateAfter(step: Step): MsgState {
  switch (step.type) {
    case "published":
      return step.availableAt !== undefined ? "delayed" : "ready";
    case "received":
    case "lease_extended":
      return "leased";
    case "acked":
      return "acked";
    case "nacked":
    case "lease_expired":
      return step.availableAt !== undefined ? "delayed" : "ready";
    case "dead_lettered":
      return "dead";
    case "promoted":
    case "requeued":
      return "ready";
  }
}

function timeWithMs(ms: number): string {
  return `${formatClock(ms)}.${String(new Date(ms).getMilliseconds()).padStart(3, "0")}`;
}

function Now({ t, now, config }: { t: MessageTrack; now: number; config: QueueConfig | null }) {
  const last = t.steps.at(-1);
  return (
    <section className={s.now} aria-label="Now">
      <p className={s.nowText}>{explainNow(t, now, config)}</p>
      {t.state === "leased" && t.leaseDeadline !== undefined && last && (
        <Countdown end={t.leaseDeadline} total={t.leaseDeadline - last.at} color={STATE_VAR.leased} label="Lease runs out" />
      )}
      {t.state === "delayed" && t.availableAt !== undefined && last && (
        <Countdown end={t.availableAt} total={t.availableAt - last.at} color={STATE_VAR.delayed} label="Ready" />
      )}
    </section>
  );
}

function Body({ t }: { t: MessageTrack }) {
  const on = useStore((st) => st.conn.includeBodies, []);
  if (t.hasBody) return <pre className={s.body}>{JSON.stringify(t.body, null, 2)}</pre>;
  if (!on)
    return (
      <div className={s.bodyNote}>
        <p>Payloads are hidden. Turning them on asks the broker to include each message's body as it is published.</p>
        <Button size="sm" onClick={() => setShowPayloads(true)}>
          <Icon name="eye" size={14} /> Show payloads
        </Button>
      </div>
    );
  return (
    <p className={s.bodyNote}>
      {t.sawPublish ? "This message was published before payloads were turned on, so this tab never received its body." : "This tab never saw this message published, so it has no body for it."}
    </p>
  );
}

export function MessageDrawer({ queue, id }: { queue: string; id: number }) {
  const t = useStore((st) => st.queues.get(queue)?.messages.get(id), [queue, id]);
  const config = useStore((st) => st.queues.get(queue)?.config ?? null, [queue]);
  const observedSince = useStore((st) => st.queues.get(queue)?.observedSince ?? st.openedAt, [queue]);
  const now = useNow(1000);
  const heading = useRef<HTMLHeadingElement>(null);
  const close = () => navigate({ name: "queue", queue, tab: "messages" });

  // Move focus into the drawer when it opens on a new message, and let
  // Escape close it from anywhere.
  useEffect(() => heading.current?.focus(), [id]);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape" && !e.defaultPrevented) close();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  });

  return (
    <m.aside
      className={s.drawer}
      aria-labelledby="drawer-title"
      initial={{ opacity: 0, x: 24 }}
      // The slide settles on a spring; the fade is a short tween, so the panel
      // is solid well before the slide has finished.
      animate={{ opacity: 1, x: 0, transition: { x: { type: "spring", ...spring.gentle }, opacity: { duration: sec(duration.small) } } }}
      exit={{ opacity: 0, x: 16, transition: { duration: sec(duration.medium * (2 / 3)) } }}
      data-testid="message-drawer"
    >
      <header className={s.head}>
        <h2 id="drawer-title" ref={heading} tabIndex={-1} className={s.title}>
          Message <span className="mono">#{id}</span>
        </h2>
        {t && (
          <span className={s.state}>
            <StateGlyph state={t.state} size={12} />
            {STATE_LABEL[t.state]}
          </span>
        )}
        <Button variant="ghost" size="sm" onClick={close} aria-label="Close the message (Escape)">
          <Icon name="x" size={14} />
        </Button>
      </header>

      {!t ? (
        <div className={s.unknown}>
          <p>This tab has not seen message #{id} in {queue}.</p>
          <p>
            A tab can only show what happened while it was watching, since {formatClock(observedSince)}. A message that has not moved since then, or an acked one this tab has since let go of, is only
            in the counts. If it was dead-lettered, it is listed with the <a href={href({ name: "queue", queue, tab: "dead" })}>dead letters</a>.
          </p>
        </div>
      ) : (
        <div className={s.scroll}>
          <Now t={t} now={now} config={config} />
          <dl className={s.facts}>
            <div>
              <dt>Attempt</dt>
              <dd>
                {t.attempt}
                {config ? ` of ${config.max_attempts}` : ""}
              </dd>
            </div>
            {t.consumer && (
              <div>
                <dt>Held by</dt>
                <dd className="mono">{t.consumer}</dd>
              </div>
            )}
            {t.dedupeKey && (
              <div>
                <dt>Dedupe key</dt>
                <dd className="mono">{t.dedupeKey}</dd>
              </div>
            )}
            <div>
              <dt>Last change</dt>
              <dd>{formatDuration(now - t.lastAt)} ago</dd>
            </div>
          </dl>

          <section aria-labelledby="timeline-title">
            <h3 id="timeline-title" className={s.h3}>
              What happened
            </h3>
            {!t.sawPublish && (
              <p className={s.note}>This message was published before this tab started watching, so its story starts partway through.</p>
            )}
            {t.droppedSteps > 0 && <p className={s.note}>{t.droppedSteps} earlier steps are not shown: this tab keeps the last {MAX_STEPS}.</p>}
            {t.stale && <p className={s.note}>This tab was disconnected for a while, so this message may have moved on since its last step below.</p>}
            <ol className={s.timeline}>
              {t.steps.map((step, i) => {
                const prev = t.steps[i - 1];
                return (
                  <m.li key={step.seq} className={s.step} initial={{ opacity: 0, y: 4 }} animate={{ opacity: 1, y: 0 }} transition={{ duration: sec(duration.small) }}>
                    <span className={s.rail} aria-hidden="true">
                      <StateGlyph state={stateAfter(step)} size={12} />
                    </span>
                    <div className={s.stepBody}>
                      <div className={s.stepHead}>
                        <span className={s.stepLabel}>{stepLabel(step)}</span>
                        <time className={s.time} dateTime={new Date(step.at).toISOString()}>
                          {timeWithMs(step.at)}
                        </time>
                        {prev && <span className={s.delta}>+{formatDuration(step.at - prev.at)}</span>}
                      </div>
                      <p className={s.why}>{explainStep(t, i, config)}</p>
                    </div>
                  </m.li>
                );
              })}
            </ol>
          </section>

          <section aria-labelledby="body-title">
            <h3 id="body-title" className={s.h3}>
              Body
            </h3>
            <Body t={t} />
          </section>
        </div>
      )}
    </m.aside>
  );
}
