// Whole-page states: no broker, no queues. Designed, not afterthoughts:
// each says what is happening, what it means, and the one thing to do next.
import type { ReactNode } from "react";
import { m } from "motion/react";
import { client, useNow, useStore } from "../live";
import { Button } from "../primitives/Button";
import { CopyCommand } from "../primitives/CopyCommand";
import { Icon, type IconName } from "../primitives/Icon";
import { spring } from "../../tokens/tokens";

function Panel({ icon, tone, title, children }: { icon: IconName; tone: string; title: string; children: ReactNode }) {
  return (
    <m.section
      initial={{ opacity: 0, y: 8 }}
      animate={{ opacity: 1, y: 0, transition: { type: "spring", ...spring.gentle } }}
      style={{ maxWidth: 560, margin: "12vh auto 0", padding: "0 24px", textAlign: "center", display: "flex", flexDirection: "column", alignItems: "center", gap: 14 }}
    >
      <div
        style={{
          width: 44,
          height: 44,
          borderRadius: 12,
          display: "grid",
          placeItems: "center",
          background: "var(--surface-2)",
          border: "1px solid var(--border)",
          color: tone,
        }}
      >
        <Icon name={icon} size={20} />
      </div>
      <h1 style={{ fontSize: 20, fontWeight: 600, letterSpacing: "-0.01em" }}>{title}</h1>
      {children}
    </m.section>
  );
}

const muted = { color: "var(--text-muted)", maxWidth: 460 } as const;

export function Unreachable() {
  const retryAt = useStore((s) => s.conn.retryAt, []);
  const now = useNow(250);
  const secs = retryAt ? Math.max(0, Math.ceil((retryAt - now) / 1000)) : 0;
  return (
    <Panel icon="plug" tone="var(--state-dead)" title="Can't reach the broker">
      <p style={muted}>
        This page is served by RelayMQ, but nothing is answering on <code>{location.host}</code> right now. If you stopped it, start it again — this
        page reconnects by itself and picks up exactly where the broker is.
      </p>
      <CopyCommand command="./relaymq" label="Start the broker" />
      <div style={{ display: "flex", alignItems: "center", gap: 12, color: "var(--text-muted)", fontSize: 12 }}>
        <span aria-live="polite" className="mono">
          {secs > 0 ? `Trying again in ${secs}s` : "Trying now…"}
        </span>
        <Button size="sm" onClick={() => client.retryNow()}>
          <Icon name="refresh" size={14} /> Retry now
        </Button>
      </div>
    </Panel>
  );
}

export function Connecting() {
  return (
    <div role="status" aria-label="Connecting to the broker" style={{ display: "grid", placeItems: "center", height: "60vh", color: "var(--text-muted)" }}>
      <span style={{ display: "inline-flex", gap: 10, alignItems: "center" }}>
        <span aria-hidden="true" className="spinner" />
        Connecting to the broker…
      </span>
    </div>
  );
}

export function NoQueues({ onSimulate }: { onSimulate: () => void }) {
  const cmd = `curl -X POST ${location.origin}/v1/queues/hello/messages -d '{"body":"hi"}'`;
  return (
    <Panel icon="inbox" tone="var(--text)" title="No queues yet">
      <p style={muted}>
        A queue appears the moment something is published to it. Publish one message and watch it land here — or let RelayMQ simulate producers and
        consumers for you.
      </p>
      <CopyCommand command={cmd} label="Publish a first message" />
      <div style={{ display: "flex", gap: 8, marginTop: 4 }}>
        <Button variant="primary" onClick={onSimulate}>
          <Icon name="flask" size={14} /> Start a simulation
        </Button>
      </div>
    </Panel>
  );
}
