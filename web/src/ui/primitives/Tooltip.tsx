import { cloneElement, isValidElement, useId, type ReactElement, type ReactNode } from "react";
import s from "./Tooltip.module.css";

/**
 * A tooltip that works by keyboard as well as by mouse: it shows on focus,
 * and the child is described by it (aria-describedby), so a screen reader
 * reads it too. The child must be focusable.
 */
export function Tooltip({ content, children, placement = "above", align = "center" }: { content: ReactNode; children: ReactElement<{ "aria-describedby"?: string }>; placement?: "above" | "below"; align?: "center" | "end" }) {
  const id = useId();
  const child = isValidElement(children) ? cloneElement(children, { "aria-describedby": id }) : children;
  return (
    <span className={[s.wrap, placement === "below" ? s.below : "", align === "end" ? s.end : ""].join(" ")}>
      {child}
      <span role="tooltip" id={id} className={s.tip}>
        {content}
      </span>
    </span>
  );
}
