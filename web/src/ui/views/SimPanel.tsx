// The simulation panel (INTERFACE D-024): start and stop a simulation on the
// sandbox queue, shape it with four sliders or a scenario, and break
// individual consumers on purpose. A docked side panel, not a dialog, so the
// flow stays in view while you change things.
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { m } from "motion/react";
import { formatClock, formatDuration } from "../../data/explain";
import { LIMITS, SIM_QUEUE, type SimSettings, type SimView, type SimWorkerView } from "../../sim/engine";
import { dismissPrevious, onResumedAfterLeaving, simulation } from "../../sim/session";
import type { Previous } from "../../sim/record";
import { duration, spring } from "../../tokens/tokens";
import { sec } from "../motion";
import { useNow, useStore } from "../live";
import { setSimPanel, usePrevious, useSimView } from "../sim";
import { Button } from "../primitives/Button";
import { Icon } from "../primitives/Icon";
import { Slider } from "../primitives/Slider";
import { toast } from "../primitives/toast";
import { announce } from "../primitives/announce";
import s from "./SimPanel.module.css";

export const SCENARIOS: readonly { name: string; hint: string; settings: SimSettings }[] = [
  { name: "Healthy", hint: "Consumers keep up and nothing fails.", settings: { rate: 20, consumers: 3, processingMs: 300, failPct: 0 } },
  {
    name: "Flaky",
    hint: "Three in ten deliveries fail. Each is retried after a backoff, and a few run out of attempts.",
    settings: { rate: 20, consumers: 3, processingMs: 300, failPct: 30 },
  },
  {
    name: "Overloaded",
    hint: "Messages arrive faster than two consumers can finish them, so the backlog grows.",
    settings: { rate: 60, consumers: 2, processingMs: 800, failPct: 0 },
  },
  { name: "Drain", hint: "Nothing new is published, and six quick consumers empty the queue.", settings: { rate: 0, consumers: 6, processingMs: 100, failPct: 0 } },
];

const WORK_STOPS = [50, 100, 150, 200, 300, 500, 750, 1000, 1500, 2000, 3000, 4000, 5000] as const;

const same = (a: SimSettings, b: SimSettings) => a.rate === b.rate && a.consumers === b.consumers && a.processingMs === b.processingMs && a.failPct === b.failPct;

/** Starts a simulation and opens the panel to show it. For the empty state and the leftover notice. */
export function startSimulation(settings?: Partial<SimSettings>): void {
  setSimPanel(true);
  void simulation.start(settings);
}

/**
 * Deletes the sandbox queue, so the broker is as it was before the first
 * simulation, then closes the panel. The queue_deleted event takes the queue
 * off every screen, and an empty broker shows its "No queues yet" state again.
 */
export async function removeSandbox(): Promise<boolean> {
  try {
    await simulation.removeQueue();
  } catch (e) {
    toast({ tone: "error", icon: "trash", title: `Could not remove ${SIM_QUEUE}`, body: (e as Error).message }, 10_000);
    return false;
  }
  dismissPrevious();
  setSimPanel(false);
  toast({ tone: "success", icon: "trash", title: `Removed the ${SIM_QUEUE} queue`, body: "It and every message in it are gone." });
  return true;
}

/** How many messages the sandbox holds in all, or -1 when there is no sandbox queue. */
function useSandboxSize(): number {
  return useStore((st) => {
    const q = st.queues.get(SIM_QUEUE);
    return q ? q.stats.ready + q.stats.delayed + q.stats.leased + q.stats.dead : -1;
  }, []);
}

export function SimPanel() {
  const v = useSimView();
  const prev = usePrevious();
  const heading = useRef<HTMLHeadingElement>(null);
  const opener = useRef<Element | null>(null);

  // Focus the heading on open; on close, give focus back to whatever opened
  // the panel, but only if focus was still inside it.
  useLayoutEffect(() => {
    opener.current = document.activeElement;
    heading.current?.focus();
    const panel = heading.current?.closest("aside");
    return () => {
      if (panel?.contains(document.activeElement) || document.activeElement === document.body) (opener.current as HTMLElement | null)?.focus?.();
    };
  }, []);

  const active = SCENARIOS.find((sc) => same(sc.settings, v.settings));
  const running = v.status !== "idle";

  return (
    <m.aside
      id="sim-panel"
      className={s.panel}
      aria-labelledby="sim-title"
      initial={{ opacity: 0, x: 24 }}
      animate={{ opacity: 1, x: 0, transition: { x: { type: "spring", ...spring.gentle }, opacity: { duration: sec(duration.small) } } }}
      exit={{ opacity: 0, x: 16, transition: { duration: sec(duration.medium * (2 / 3)) } }}
      onKeyDown={(e) => {
        if (e.key !== "Escape") return;
        e.stopPropagation();
        setSimPanel(false);
      }}
      data-testid="sim-panel"
    >
      <header className={s.head}>
        <h2 id="sim-title" ref={heading} tabIndex={-1} className={s.title}>
          Simulation
        </h2>
        <span className={s.badge}>SIMULATED</span>
        <span className={s.spacer} />
        <Button variant="ghost" size="sm" iconOnly aria-label="Close the simulation panel" onClick={() => setSimPanel(false)}>
          <Icon name="x" size={14} />
        </Button>
      </header>

      <div className={s.body}>
        <p className={s.lede}>
          Producers and consumers that run in this tab and use the same API as your code, on a queue of their own:{" "}
          <span className="mono">{SIM_QUEUE}</span>. Nothing else is touched.
        </p>

        <RunBar v={v} prev={prev} />
        {prev.kind === "closed" && !running && <Leftover record={prev.record} compact />}

        <section className={s.section} aria-labelledby="sim-scenarios">
          <h3 id="sim-scenarios" className={s.h3}>
            Scenario
          </h3>
          <div className={s.scenarios} role="group" aria-labelledby="sim-scenarios">
            {SCENARIOS.map((sc) => (
              <button key={sc.name} type="button" className={s.scenario} aria-pressed={active === sc} onClick={() => simulation.set(sc.settings)}>
                {sc.name}
              </button>
            ))}
          </div>
          <p className={s.scenarioHint} aria-live="polite">
            {active ? active.hint : "Your own mix. Pick a scenario to start from one of ours."}
          </p>
        </section>

        <section className={s.section} aria-labelledby="sim-controls">
          <h3 id="sim-controls" className={s.h3}>
            Controls
          </h3>
          <Controls v={v} />
        </section>

        {running && (
          <section className={s.section} aria-labelledby="sim-consumers">
            <h3 id="sim-consumers" className={s.h3}>
              Consumers
            </h3>
            <Workers v={v} />
          </section>
        )}

        {(running || v.totals.published > 0) && <Totals v={v} />}

        <p className={s.foot}>
          <Icon name="info" size={12} /> Closing this tab stops the simulation, and its consumers give back whatever they hold.
        </p>
      </div>
    </m.aside>
  );
}

function RunBar({ v, prev }: { v: SimView; prev: Previous }) {
  const now = useNow(1000);
  if (v.status === "running") {
    const elapsed = v.startedAt === undefined ? 0 : Math.max(0, now - v.startedAt);
    return (
      <div className={[s.run, s.running].join(" ")}>
        <span className={s.live} aria-hidden="true" />
        <span className={s.runText}>
          Running for <span className="mono">{clock(elapsed)}</span>
        </span>
        <Button variant="secondary" size="sm" onClick={() => void simulation.stop()}>
          <Icon name="stop" size={12} /> Stop
        </Button>
      </div>
    );
  }
  const elsewhere = prev.kind === "elsewhere";
  return (
    <div className={s.runBlock}>
      <div className={s.run}>
        <span className={s.runText}>{v.status === "starting" ? "Setting up the sandbox queue…" : "Not running"}</span>
        <Button variant="primary" size="sm" disabled={v.status === "starting" || elsewhere} onClick={() => void simulation.start()}>
          <Icon name="play" size={12} /> Start simulation
        </Button>
      </div>
      {elsewhere && (
        <p className={s.note} role="status">
          A simulation is already running in another tab. Stop it there first, so the two do not share consumer names.
        </p>
      )}
      {v.error && v.status === "idle" && (
        <p className={[s.note, s.error].join(" ")} role="alert">
          {v.error}
        </p>
      )}
      {v.status === "idle" && !elsewhere && <RemoveSandbox />}
    </div>
  );
}

/** Offered once a simulation has stopped and its queue is still on the broker. */
function RemoveSandbox() {
  const size = useSandboxSize();
  const [busy, setBusy] = useState(false);
  if (size < 0) return null;
  const holds = size === 0 ? "It is empty." : `It holds ${size.toLocaleString("en-US")} ${size === 1 ? "message" : "messages"}.`;
  return (
    <div className={s.cleanup}>
      <p className={s.note}>
        The <span className="mono">{SIM_QUEUE}</span> queue stays on the broker after a run. {holds} Remove it to leave the broker as it was.
      </p>
      <Button
        variant="secondary"
        size="sm"
        disabled={busy}
        onClick={() => {
          setBusy(true);
          void removeSandbox().then((ok) => {
            if (!ok) setBusy(false);
          });
        }}
      >
        <Icon name="trash" size={12} /> Remove {SIM_QUEUE} queue
      </Button>
    </div>
  );
}

const clock = (ms: number) => {
  const t = Math.floor(ms / 1000);
  return `${Math.floor(t / 60)}:${String(t % 60).padStart(2, "0")}`;
};

function Controls({ v }: { v: SimView }) {
  const maxAttempts = useStore((st) => st.queues.get(SIM_QUEUE)?.config?.max_attempts, []);
  const st = v.settings;
  const lease = formatDuration(v.leaseMs);
  return (
    <div className={s.controls}>
      <Slider
        label="Publish rate"
        value={st.rate}
        min={LIMITS.rate.min}
        max={LIMITS.rate.max}
        onChange={(rate) => simulation.set({ rate })}
        format={(n) => `${n}/s`}
        describe={(n) => (n === 0 ? "Not publishing" : `${n} ${n === 1 ? "message" : "messages"} a second`)}
      />
      <Slider
        label="Consumers"
        value={st.consumers}
        min={LIMITS.consumers.min}
        max={LIMITS.consumers.max}
        onChange={(consumers) => simulation.set({ consumers })}
        format={String}
        describe={(n) => `${n} ${n === 1 ? "consumer" : "consumers"}`}
        hint="Removing one gives back what it was working on."
      />
      <Slider
        label="Work per message"
        value={st.processingMs}
        stops={WORK_STOPS}
        onChange={(processingMs) => simulation.set({ processingMs })}
        format={formatDuration}
        describe={(n) => `About ${formatDuration(n)} per message`}
        hint={`The lease is ${lease}. Work that takes longer loses its lease, and the message goes to another consumer.`}
      />
      <Slider
        label="Failure rate"
        value={st.failPct}
        min={LIMITS.failPct.min}
        max={LIMITS.failPct.max}
        step={5}
        onChange={(failPct) => simulation.set({ failPct })}
        format={(n) => `${n}%`}
        describe={(n) => `${n} percent of deliveries fail`}
        hint={`A failed message is nacked and retried after a backoff${maxAttempts ? `. After ${maxAttempts} attempts it becomes a dead letter` : ""}.`}
      />
    </div>
  );
}

function describeWorker(w: SimWorkerView): string {
  if (w.mode === "crashed")
    return w.abandoned === undefined ? "Crashed while waiting for work, so it held nothing" : `Crashed, and abandoned its lease on #${w.abandoned}`;
  if (!w.holding) return "Waiting for work";
  const on = `#${w.holding.id}${w.holding.attempt > 1 ? `, attempt ${w.holding.attempt}` : ""}`;
  return w.mode === "slow" ? `Slow on ${on}, extending the lease` : `Working on ${on}`;
}

function Workers({ v }: { v: SimView }) {
  const crashed = v.workers.some((w) => w.mode === "crashed");
  if (v.workers.length === 0) return <p className={s.note}>No consumers. Messages wait in the queue until there is one.</p>;
  return (
    <>
      <ul className={s.workers}>
        {v.workers.map((w) => (
          <li key={w.id} className={[s.worker, s[w.mode]].join(" ")}>
            <span className={[s.dot, w.holding ? s.busy : ""].join(" ")} aria-hidden="true" />
            <span className={s.workerMain}>
              <span className={s.workerTop}>
                <span className={s.workerId}>{w.id}</span>
                {w.acked + w.failed > 0 && (
                  <span className={s.workerCount}>
                    {w.acked} done{w.failed > 0 ? `, ${w.failed} failed` : ""}
                  </span>
                )}
              </span>
              <span className={s.workerWhat}>{describeWorker(w)}</span>
            </span>
            <span className={s.workerActions}>
              {w.mode === "crashed" ? (
                <Button size="sm" variant="secondary" aria-label={`Restart ${w.id}`} onClick={() => simulation.setMode(w.id, "normal")}>
                  <Icon name="refresh" size={12} /> Restart
                </Button>
              ) : (
                <>
                  <Button
                    size="sm"
                    variant="ghost"
                    aria-pressed={w.mode === "slow"}
                    aria-label={`Slow down ${w.id}`}
                    title="Works well past its lease and keeps extending it"
                    onClick={() => simulation.setMode(w.id, w.mode === "slow" ? "normal" : "slow")}
                  >
                    <Icon name="turtle" size={12} /> Slow
                  </Button>
                  <Button
                    size="sm"
                    variant="ghost"
                    aria-label={`Crash ${w.id}`}
                    title="Stops mid-job and abandons its lease"
                    onClick={() => {
                      simulation.setMode(w.id, "crashed");
                      announce(`crash:${w.id}`, () => `${w.id} crashed. The broker redelivers what it held when the lease runs out`);
                    }}
                  >
                    <Icon name="zap" size={12} /> Crash
                  </Button>
                </>
              )}
            </span>
          </li>
        ))}
      </ul>
      {crashed && (
        <p className={s.note}>
          A crashed consumer never acks or nacks again. When its {formatDuration(v.leaseMs)} lease runs out, the broker hands the message to another consumer. Watch for
          it on the flow.
        </p>
      )}
    </>
  );
}

function Totals({ v }: { v: SimView }) {
  const t = v.totals;
  const items: [string, number, string][] = [
    ["Published", t.published, "Messages the simulated producer published"],
    ["Acked", t.acked, "Finished and acknowledged"],
    ["Failed", t.nacked, "Nacked, to be retried after a backoff"],
    ["Extended", t.extended, "Lease extensions by slow consumers"],
    ["Abandoned", t.abandoned, "Leases left behind by crashed consumers"],
    ["Lost", t.lost, "Leases that ran out before the consumer finished"],
  ];
  return (
    <section className={s.section} aria-labelledby="sim-totals">
      <h3 id="sim-totals" className={s.h3}>
        So far
        {v.status === "running" && (
          <span className={s.rates}>
            {v.rates.published}/s in · {v.rates.settled}/s done
          </span>
        )}
      </h3>
      <dl className={s.totals}>
        {items.map(([k, n, title]) => (
          <div key={k} className={s.total} title={title}>
            <dt>{k}</dt>
            <dd>{n.toLocaleString("en-US")}</dd>
          </div>
        ))}
      </dl>
    </section>
  );
}

/**
 * What an earlier visit's simulation left behind. Shown on the overview and
 * in the panel, so a sandbox full of messages never looks like a stuck queue.
 */
export function Leftover({ record, compact }: { record: { closedAt?: number; beatAt: number; returned?: number }; compact?: boolean }) {
  const q = useStore((st) => {
    const qv = st.queues.get(SIM_QUEUE);
    return qv ? qv.stats.ready + qv.stats.delayed + qv.stats.leased : -1;
  }, []);
  if (q < 0) return null; // no sandbox queue (a memory-mode broker restarted): nothing to explain
  const ended = formatClock(record.closedAt ?? record.beatAt);
  const gave =
    record.returned === undefined
      ? "Its tab went away without a goodbye, so anything its consumers held goes back to the queue when the lease runs out."
      : record.returned === 0
        ? "Its consumers were not holding anything."
        : `Its consumers gave back the ${record.returned} ${record.returned === 1 ? "message" : "messages"} they were working on, so nothing is stuck.`;
  const left =
    q === 0
      ? `The ${SIM_QUEUE} queue is empty now.`
      : `The ${q.toLocaleString("en-US")} ${q === 1 ? "message" : "messages"} in ${SIM_QUEUE} are left over from it, waiting for a consumer.`;
  return (
    <div className={[s.leftover, compact ? s.leftoverCompact : ""].join(" ")} role="region" aria-label="Left over from an earlier simulation" data-testid="sim-leftover">
      <Icon name="flask" size={14} />
      <div className={s.leftoverText}>
        <p className={s.leftoverTitle}>A simulation stopped at {ended}, when its tab closed.</p>
        <p className={s.leftoverBody}>
          {gave} {left}
        </p>
        <div className={s.leftoverActions}>
          {q > 0 && (
            <Button size="sm" variant="secondary" onClick={() => startSimulation(SCENARIOS.find((x) => x.name === "Drain")!.settings)}>
              Drain it
            </Button>
          )}
          <Button size="sm" variant="ghost" onClick={() => startSimulation()}>
            <Icon name="play" size={12} /> Resume simulation
          </Button>
          <Button size="sm" variant="ghost" onClick={() => void removeSandbox()}>
            <Icon name="trash" size={12} /> Remove it
          </Button>
          <Button size="sm" variant="ghost" onClick={dismissPrevious}>
            Dismiss
          </Button>
        </div>
      </div>
    </div>
  );
}

/** Toasts for things that happen to a simulation while nobody is looking at the panel. Mount once. */
export function useSimNotices(): void {
  useEffect(() => {
    let was = simulation.getView().status;
    const off = simulation.subscribe(() => {
      const v = simulation.getView();
      if (was === "running" && v.status === "idle" && v.error) {
        toast({ tone: "error", icon: "flask", title: "Simulation stopped", body: v.error }, 10_000);
      }
      was = v.status;
    });
    const offShow = onResumedAfterLeaving((n) =>
      toast(
        {
          tone: "info",
          icon: "flask",
          title: "The simulation stopped when you left",
          body: n > 0 ? `Its consumers gave back the ${n} ${n === 1 ? "message" : "messages"} they held.` : "Its consumers were not holding anything.",
          action: { label: "Start again", run: () => startSimulation() },
        },
        10_000,
      ),
    );
    return () => {
      off();
      offShow();
    };
  }, []);
}
