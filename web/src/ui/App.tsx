import { lazy, Suspense, useEffect, useState } from "react";
import { MotionProvider } from "./motion";
import { Toaster, toast } from "./primitives/toast";
import { ConnectionPill } from "./views/ConnectionPill";
import { Rail } from "./views/Rail";
import { href, useRoute } from "./router";
import { store, useNow, useStore } from "./live";
import { eventRate } from "../data/selectors";
import { Connecting, NoQueues, Unreachable } from "./views/States";
import { Overview } from "./views/Overview";
import { QueuePage } from "./views/QueuePage";
import { JumpTo } from "./views/JumpTo";
import { Icon } from "./primitives/Icon";
import { Button } from "./primitives/Button";
import { NumberTicker } from "./primitives/NumberTicker";
import { setAnnouncer } from "./primitives/announce";
import { AnimatePresence } from "motion/react";
import { SimPanel, startSimulation, useSimNotices } from "./views/SimPanel";
import { setSimPanel, useSimPanelOpen, useSimView } from "./sim";
import s from "./App.module.css";

// Development only: a static `import.meta.env.DEV` check lets the production
// build drop the inspector and its import entirely.
const EventInspector = import.meta.env.DEV ? lazy(() => import("./views/EventInspector")) : null;

function useDevInspector(): [boolean, (v: boolean) => void] {
  const [open, setOpen] = useState(false);
  useEffect(() => {
    if (!EventInspector) return;
    const onKey = (e: KeyboardEvent) => {
      const t = e.target as HTMLElement;
      if (e.key === "`" && !/INPUT|TEXTAREA|SELECT/.test(t.tagName)) setOpen((o) => !o);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);
  return [open, setOpen];
}

function Brand() {
  return (
    <a href="#/" className={s.brand} aria-label="RelayMQ overview">
      <svg width="22" height="22" viewBox="0 0 32 32" aria-hidden="true">
        <rect width="32" height="32" rx="8" fill="#1A1A1A" />
        <circle cx="10" cy="16" r="3.5" fill="#D4D4D4" />
        <circle cx="22" cy="16" r="3.5" fill="#FF6A00" />
        <path d="M13.5 16h5" stroke="#8A8A8A" strokeWidth="2" strokeLinecap="round" />
      </svg>
      <span>RelayMQ</span>
    </a>
  );
}

function Rate() {
  const now = useNow(1000);
  const rate = useStore((st) => Math.round(eventRate(st, now)), [now]);
  return (
    <span className={s.rate} title="Events per second, all queues, last 3 seconds">
      <NumberTicker value={rate} />
      <span>events/s</span>
    </span>
  );
}

function Crumbs() {
  const route = useRoute();
  return (
    <nav aria-label="Breadcrumb" className={s.crumbs}>
      <a href="#/">Overview</a>
      {route.name === "queue" && (
        <>
          <Icon name="chevronRight" size={12} />
          <a href={href({ name: "queue", queue: route.queue, tab: "messages" })} className={s.crumbCurrent} aria-current="page">
            {route.queue}
          </a>
        </>
      )}
    </nav>
  );
}

/** Watches for a broker restart and says so once, when the stream is live again. */
function useRestartNotice() {
  useEffect(() => {
    let seen = store.getState().conn.restartedAt;
    return store.subscribe(() => {
      const c = store.getState().conn;
      if (c.restartedAt !== seen && c.phase === "live") {
        seen = c.restartedAt;
        const lost = (c.lastCatchUp?.removed.length ?? 0) + (c.lastCatchUp?.reset.length ?? 0);
        if (lost > 0)
          toast(
            {
              tone: "error",
              icon: "refresh",
              title: "Broker restarted without its data",
              body: "It runs in memory (--data-dir memory), so its queues and messages are gone. What this tab showed before has been cleared.",
            },
            10_000,
          );
        else toast({ tone: "activity", icon: "refresh", title: "Broker restarted", body: "Its queues came back from disk. Every count was re-read, so nothing on screen is stale." }, 7000);
      }
    });
  }, []);
}

function Main() {
  const route = useRoute();
  const phase = useStore((st) => st.conn.phase, []);
  const everLive = useStore((st) => st.conn.liveSince !== undefined, []);
  const attempt = useStore((st) => st.conn.attempt, []);
  const queueCount = useStore((st) => st.queues.size, []);

  if (!everLive) {
    if (phase === "reconnecting" || attempt > 0) return <Unreachable />;
    return <Connecting />;
  }
  if (route.name === "queue") return <QueuePage queue={route.queue} tab={route.tab} message={route.message} />;
  if (queueCount === 0) return <NoQueues onSimulate={() => startSimulation()} />;
  return <Overview />;
}

/** Opens and closes the simulation panel, and says when a simulation is running. */
function SimulateButton({ open }: { open: boolean }) {
  const running = useSimView().status === "running";
  return (
    <Button
      variant={running ? "secondary" : "primary"}
      size="sm"
      aria-expanded={open}
      aria-controls={open ? "sim-panel" : undefined}
      className={running ? s.simulating : undefined}
      onClick={() => setSimPanel(!open)}
    >
      {running ? <span className={s.simDot} aria-hidden="true" /> : <Icon name="flask" size={14} />}
      {running ? "Simulating" : "Simulate"}
    </Button>
  );
}

export function App() {
  const simOpen = useSimPanelOpen();
  // The panel's grid column stays until its exit animation has finished,
  // so the panel slides out instead of vanishing with its column.
  const [simColumn, setSimColumn] = useState(simOpen);
  if (simOpen && !simColumn) setSimColumn(true);
  useSimNotices();
  const [announcement, setAnnouncement] = useState("");
  const [inspector, setInspector] = useDevInspector();
  useRestartNotice();
  useEffect(() => {
    setAnnouncer(setAnnouncement);
    return () => setAnnouncer(null);
  }, []);

  return (
    <MotionProvider>
      <a href="#main" className="skip-link">
        Skip to content
      </a>
      <div className={[s.app, simColumn ? s.withSim : ""].join(" ")}>
        <header className={s.top}>
          <Brand />
          <Crumbs />
          <span className={s.spacer} />
          <JumpTo />
          <Rate />
          <SimulateButton open={simOpen} />
          <ConnectionPill />
        </header>
        <aside className={s.rail}>
          <Rail />
        </aside>
        <main id="main" className={s.main} tabIndex={-1}>
          <Main />
        </main>
        <AnimatePresence onExitComplete={() => setSimColumn(false)}>{simOpen && <SimPanel key="sim" />}</AnimatePresence>
        {/* Inside the grid only to inherit --sim-w; it is fixed, so it takes no cell. */}
        <Toaster />
      </div>
      <div aria-live="polite" aria-atomic="true" className="sr-only">
        {announcement}
      </div>
      {EventInspector && inspector && (
        <Suspense fallback={null}>
          <EventInspector onClose={() => setInspector(false)} />
        </Suspense>
      )}
    </MotionProvider>
  );
}
