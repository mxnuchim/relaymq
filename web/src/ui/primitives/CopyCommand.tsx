import { useState } from "react";
import { Icon } from "./Icon";

/** A one-line shell command with a copy button. */
export function CopyCommand({ command, label }: { command: string; label?: string }) {
  const [copied, setCopied] = useState(false);
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(command);
      setCopied(true);
      setTimeout(() => setCopied(false), 1400);
    } catch {
      // Clipboard can be refused (insecure context, permissions); the
      // command is still selectable text.
    }
  };
  return (
    <div
      style={{
        display: "flex",
        alignItems: "center",
        gap: 8,
        padding: "8px 8px 8px 14px",
        borderRadius: 10,
        background: "var(--surface)",
        border: "1px solid var(--border)",
        fontFamily: "var(--font-mono)",
        fontSize: 12,
        textAlign: "left",
        maxWidth: "100%",
      }}
    >
      <span aria-hidden="true" style={{ color: "var(--text-muted)", userSelect: "none" }}>
        $
      </span>
      {/* Focusable because it scrolls sideways: a keyboard user must be able to
          reach the end of a long command (WCAG 2.1.1, axe scrollable-region-focusable). */}
      <code tabIndex={0} style={{ flex: 1, overflowX: "auto", whiteSpace: "nowrap", padding: "4px 0" }} aria-label={label}>
        {command}
      </code>
      <button
        onClick={copy}
        aria-label={copied ? "Copied" : "Copy command"}
        style={{
          display: "inline-flex",
          alignItems: "center",
          gap: 6,
          height: 26,
          padding: "0 8px",
          borderRadius: 6,
          border: "1px solid var(--border)",
          background: "var(--surface-2)",
          color: copied ? "var(--state-acked)" : "var(--text-muted)",
          fontSize: 12,
          fontFamily: "var(--font-ui)",
          transition: "color 120ms",
        }}
      >
        <Icon name={copied ? "check" : "copy"} size={14} />
        {copied ? "Copied" : "Copy"}
      </button>
    </div>
  );
}
