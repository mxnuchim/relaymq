// Toasts: short, non-blocking notices (a requeue rolled back, the broker
// restarted). At most three on screen; the oldest leaves first.
import { useSyncExternalStore, type ReactNode } from "react";
import { AnimatePresence, m } from "motion/react";
import { Icon, type IconName } from "./Icon";
import { duration, ease, spring } from "../../tokens/tokens";
import { bezier, sec } from "../motion";

export interface Toast {
  id: number;
  title: string;
  body?: ReactNode;
  tone: "info" | "success" | "error" | "activity";
  icon?: IconName;
  action?: { label: string; run: () => void };
}

let toasts: Toast[] = [];
let nextId = 1;
const subs = new Set<() => void>();
const emit = () => subs.forEach((f) => f());

export function toast(t: Omit<Toast, "id">, ttl = 5000): number {
  const id = nextId++;
  toasts = [...toasts, { ...t, id }].slice(-3);
  emit();
  if (ttl > 0) setTimeout(() => dismiss(id), ttl);
  return id;
}

export function dismiss(id: number): void {
  const next = toasts.filter((t) => t.id !== id);
  if (next.length !== toasts.length) {
    toasts = next;
    emit();
  }
}

const toneColor: Record<Toast["tone"], string> = {
  info: "var(--text-muted)",
  success: "var(--state-acked)",
  error: "var(--state-dead)",
  activity: "var(--accent)",
};

export function Toaster() {
  const list = useSyncExternalStore(
    (f) => (subs.add(f), () => subs.delete(f)),
    () => toasts,
    () => toasts,
  );
  return (
    <div
      aria-live="polite"
      style={{ position: "fixed", right: "calc(var(--sim-w, 0px) + 16px)", bottom: 16, zIndex: 50, display: "flex", flexDirection: "column", gap: 8, width: 340, pointerEvents: "none" }}
    >
      <AnimatePresence initial={false}>
        {list.map((t) => (
          <m.div
            key={t.id}
            layout
            initial={{ opacity: 0, y: 12, scale: 0.98 }}
            animate={{ opacity: 1, y: 0, scale: 1, transition: { type: "spring", ...spring.gentle } }}
            exit={{ opacity: 0, x: 24, transition: { duration: sec(duration.small), ease: bezier(ease.exit) } }}
            role={t.tone === "error" ? "alert" : "status"}
            style={{
              pointerEvents: "auto",
              display: "flex",
              gap: 10,
              alignItems: "flex-start",
              padding: "12px 12px 12px 14px",
              borderRadius: 12,
              background: "var(--surface-2)",
              border: "1px solid var(--border-strong)",
              boxShadow: "0 12px 32px rgba(0,0,0,0.5)",
            }}
          >
            <span style={{ color: toneColor[t.tone], marginTop: 1 }}>
              <Icon name={t.icon ?? (t.tone === "error" ? "info" : t.tone === "success" ? "check" : "info")} />
            </span>
            <div style={{ flex: 1, minWidth: 0 }}>
              <div style={{ fontWeight: 600 }}>{t.title}</div>
              {t.body && <div style={{ color: "var(--text-muted)", fontSize: 12, marginTop: 2 }}>{t.body}</div>}
              {t.action && (
                <button
                  onClick={() => {
                    t.action!.run();
                    dismiss(t.id);
                  }}
                  style={{ marginTop: 8, background: "none", border: 0, padding: 0, color: "var(--accent)", fontWeight: 600, fontSize: 12 }}
                >
                  {t.action.label}
                </button>
              )}
            </div>
            <button aria-label="Dismiss" onClick={() => dismiss(t.id)} style={{ background: "none", border: 0, padding: 2, color: "var(--text-muted)", borderRadius: 4 }}>
              <Icon name="x" size={14} />
            </button>
          </m.div>
        ))}
      </AnimatePresence>
    </div>
  );
}
