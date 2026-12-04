// A fixed-row-height virtual list. Only the rows in view (plus a few either
// side) are in the DOM, so a list of 10,000 events costs the same as a list
// of 30. Rows are placed with transform, never top, so scrolling never
// triggers layout of the rows themselves.
import { useLayoutEffect, useRef, useState, type CSSProperties, type ReactNode } from "react";

export function VirtualList<T>({
  items,
  rowHeight,
  render,
  getKey,
  overscan = 6,
  className,
  label,
  emptyText,
  style,
}: {
  items: readonly T[];
  rowHeight: number;
  render: (item: T, index: number) => ReactNode;
  getKey: (item: T, index: number) => string | number;
  overscan?: number;
  className?: string;
  label: string;
  emptyText?: string;
  style?: CSSProperties;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const [view, setView] = useState({ top: 0, height: 600 });

  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const measure = () => setView({ top: el.scrollTop, height: el.clientHeight });
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    let raf = 0;
    const onScroll = () => {
      cancelAnimationFrame(raf);
      raf = requestAnimationFrame(measure);
    };
    el.addEventListener("scroll", onScroll, { passive: true });
    return () => {
      ro.disconnect();
      el.removeEventListener("scroll", onScroll);
      cancelAnimationFrame(raf);
    };
  }, []);

  const first = Math.max(0, Math.floor(view.top / rowHeight) - overscan);
  const last = Math.min(items.length, Math.ceil((view.top + view.height) / rowHeight) + overscan);
  const rows: ReactNode[] = [];
  for (let i = first; i < last; i++) {
    const item = items[i]!;
    rows.push(
      <div
        key={getKey(item, i)}
        role="listitem"
        aria-setsize={items.length}
        aria-posinset={i + 1}
        style={{ position: "absolute", left: 0, right: 0, height: rowHeight, transform: `translateY(${i * rowHeight}px)` }}
      >
        {render(item, i)}
      </div>,
    );
  }
  return (
    <div ref={ref} className={className} style={{ overflowY: "auto", position: "relative", contain: "strict", ...style }} role="list" aria-label={label}>
      {items.length === 0 && emptyText ? (
        <p style={{ padding: 16, color: "var(--text-muted)" }}>{emptyText}</p>
      ) : (
        <div style={{ height: items.length * rowHeight, position: "relative" }}>{rows}</div>
      )}
    </div>
  );
}
