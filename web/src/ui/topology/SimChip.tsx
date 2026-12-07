// A simulated consumer on the flow view, as a button that opens a menu of
// things to do to it (D-008: failure simulation lives on the canvas).
//
// The menu is a native popover, so it sits in the top layer: the flow stage
// clips its children (contain: paint), and a menu drawn inside it would be
// cut off at the bottom lane. The top layer also gives light dismiss and
// Escape for free. Its position is set from the chip's rectangle when it
// opens, and kept beside the chip as the page scrolls.
import { useEffect, useId, useRef, useState, type CSSProperties, type KeyboardEvent, type ReactNode } from "react";
import type { ConsumerMode } from "../../sim/engine";
import { simulation } from "../../sim/session";
import { formatDuration } from "../../data/explain";
import { announce } from "../primitives/announce";
import { Icon, type IconName } from "../primitives/Icon";
import s from "./SimChip.module.css";

interface Item {
  label: string;
  hint: string;
  icon: IconName;
  run: () => void;
}

const MENU_W = 248;

/**
 * Puts the menu beside its chip: to the left (consumers sit at the right
 * edge of the flow), centred on it, or below it if the left has no room.
 * Returns false when the chip is out of the viewport.
 */
function place(el: HTMLElement, chip: HTMLElement | null): boolean {
  if (!chip) return false;
  const r = chip.getBoundingClientRect();
  if (r.bottom < 0 || r.top > innerHeight || r.right < 0 || r.left > innerWidth) return false;
  const h = el.offsetHeight;
  let left = r.left - MENU_W - 8;
  let top = r.top + r.height / 2 - h / 2;
  if (left < 8) {
    left = Math.max(8, Math.min(r.left, innerWidth - MENU_W - 8));
    top = r.bottom + 6;
  }
  top = Math.max(8, Math.min(top, innerHeight - h - 8));
  el.style.left = `${Math.round(left)}px`;
  el.style.top = `${Math.round(top)}px`;
  return true;
}

export function SimChip({ id, mode, className, style, children }: { id: string; mode: ConsumerMode; className: string; style: CSSProperties; children: ReactNode }) {
  const button = useRef<HTMLButtonElement>(null);
  const menu = useRef<HTMLDivElement>(null);
  const menuId = useId();
  const [expanded, setExpanded] = useState(false);
  const lease = formatDuration(simulation.getView().leaseMs);

  const items: Item[] =
    mode === "crashed"
      ? [{ label: "Restart it", hint: "It starts asking for work again.", icon: "refresh", run: () => simulation.setMode(id, "normal") }]
      : [
          {
            label: "Crash it",
            hint: `Stops mid-job and abandons its lease. The broker redelivers in ${lease}.`,
            icon: "zap",
            run: () => {
              simulation.setMode(id, "crashed");
              announce(`crash:${id}`, () => `${id} crashed. The broker redelivers what it held when the lease runs out`);
            },
          },
          mode === "slow"
            ? { label: "Back to normal speed", hint: "It finishes its current message soon.", icon: "play", run: () => simulation.setMode(id, "normal") }
            : { label: "Make it slow", hint: "Works well past its lease, extending the lease to keep the message.", icon: "turtle", run: () => simulation.setMode(id, "slow") },
        ];

  useEffect(() => {
    const el = menu.current;
    if (!el) return;
    const onToggle = (e: Event) => {
      const opened = (e as ToggleEvent).newState === "open";
      setExpanded(opened);
      if (opened) return;
      // Light dismiss by clicking elsewhere moves focus there; only Escape or
      // choosing an item leaves focus nowhere, and then it goes back to the chip.
      if (!document.activeElement || document.activeElement === document.body || el.contains(document.activeElement)) button.current?.focus();
    };
    // Follow the chip when something scrolls; close only once it has left the
    // viewport. (Closing on every scroll event closed the menu as soon as a
    // pointer click scrolled the page to reach an item.)
    let frame = 0;
    const onScroll = () => {
      if (frame || !el.matches(":popover-open")) return;
      frame = requestAnimationFrame(() => {
        frame = 0;
        if (el.matches(":popover-open") && !place(el, button.current)) el.hidePopover();
      });
    };
    el.addEventListener("toggle", onToggle);
    window.addEventListener("scroll", onScroll, true);
    return () => {
      el.removeEventListener("toggle", onToggle);
      window.removeEventListener("scroll", onScroll, true);
      cancelAnimationFrame(frame);
    };
  }, []);

  const open = () => {
    const el = menu.current;
    if (!el || !button.current) return;
    if (el.matches(":popover-open")) return el.hidePopover();
    el.showPopover();
    place(el, button.current);
    el.querySelector<HTMLElement>('[role="menuitem"]')?.focus();
  };

  const onMenuKey = (e: KeyboardEvent<HTMLDivElement>) => {
    const all = [...(menu.current?.querySelectorAll<HTMLElement>('[role="menuitem"]') ?? [])];
    const i = all.indexOf(document.activeElement as HTMLElement);
    const go = (n: number) => {
      e.preventDefault();
      all[(n + all.length) % all.length]?.focus();
    };
    if (e.key === "ArrowDown") go(i + 1);
    else if (e.key === "ArrowUp") go(i - 1);
    else if (e.key === "Home") go(0);
    else if (e.key === "End") go(all.length - 1);
    else if (e.key === "Tab") menu.current?.hidePopover();
    else if (e.key === "Escape") e.stopPropagation(); // the popover closes itself; nothing behind it should react
  };

  const state = mode === "crashed" ? "crashed" : mode === "slow" ? "slow" : "simulated";
  return (
    <>
      <button
        ref={button}
        type="button"
        className={[className, s.chip].join(" ")}
        style={style}
        aria-haspopup="menu"
        aria-expanded={expanded}
        aria-controls={menuId}
        onClick={open}
        data-testid={`sim-chip-${id}`}
      >
        {children}
        {/* Named from what the chip shows, then the rest (WCAG 2.5.3). */}
        <span className="sr-only">, {state} consumer. Actions</span>
      </button>
      <div ref={menu} id={menuId} popover="auto" role="menu" aria-label={`Do something to ${id}`} className={s.menu} style={{ width: MENU_W }} onKeyDown={onMenuKey}>
        <p className={s.menuHead} aria-hidden="true">
          <span className="mono">{id}</span> · simulated
        </p>
        {items.map((it) => (
          <button
            key={it.label}
            type="button"
            role="menuitem"
            tabIndex={-1}
            className={s.item}
            onClick={() => {
              it.run();
              menu.current?.hidePopover();
            }}
          >
            <Icon name={it.icon} size={14} />
            <span className={s.itemText}>
              <span className={s.itemLabel}>{it.label}</span>
              <span className={s.itemHint}>{it.hint}</span>
            </span>
          </button>
        ))}
      </div>
    </>
  );
}
