// Jump to a message by ID (INTERFACE D-022). Opens with ⌘K / Ctrl+K, or "/"
// when no text field has focus. A native <dialog> gives focus trapping,
// Escape and the inert background for free.
import { useEffect, useRef, useState } from "react";
import { store } from "../live";
import { navigate, useRoute } from "../router";
import { resolveJump, type JumpResult } from "../../data/jump";
import { Icon } from "../primitives/Icon";
import { Kbd } from "../primitives/Kbd";
import s from "./JumpTo.module.css";

const onMac = typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.userAgent);

const isTyping = (t: EventTarget | null) => t instanceof HTMLElement && (/INPUT|TEXTAREA|SELECT/.test(t.tagName) || t.isContentEditable);

export function JumpTo() {
  const dialog = useRef<HTMLDialogElement>(null);
  const input = useRef<HTMLInputElement>(null);
  const route = useRoute();
  const current = route.name === "queue" ? route.queue : undefined;
  const [text, setText] = useState("");
  const [result, setResult] = useState<JumpResult | null>(null);

  const open = () => {
    const d = dialog.current;
    if (!d || d.open) return;
    setText("");
    setResult(null);
    d.showModal();
    input.current?.focus();
  };

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.key === "k" || e.key === "K") && (e.metaKey || e.ctrlKey)) {
        e.preventDefault();
        open();
      } else if (e.key === "/" && !e.metaKey && !e.ctrlKey && !e.altKey && !isTyping(e.target)) {
        e.preventDefault();
        open();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  const go = (queue: string, id: number) => {
    dialog.current?.close();
    navigate({ name: "queue", queue, tab: "messages", message: id });
  };

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    const r = resolveJump(text, store.getState(), current);
    if (r.kind === "go") go(r.queue, r.id);
    else setResult(r);
  };

  return (
    <>
      <button type="button" className={s.trigger} onClick={open} aria-keyshortcuts="Meta+K Control+K /">
        <Icon name="search" size={14} />
        <span>Jump to message</span>
        <Kbd>{onMac ? "⌘K" : "Ctrl K"}</Kbd>
      </button>
      <dialog
        ref={dialog}
        className={s.dialog}
        aria-labelledby="jump-title"
        // Escape belongs to the dialog while it is open: keep it from also
        // closing the message drawer underneath.
        onKeyDown={(e) => e.key === "Escape" && e.stopPropagation()}
        onClick={(e) => e.target === dialog.current && dialog.current.close()}
      >
        <form className={s.form} onSubmit={submit}>
          <h2 id="jump-title" className="sr-only">
            Jump to a message
          </h2>
          <label className={s.field}>
            <Icon name="search" size={16} />
            <span className="sr-only">Message ID</span>
            <input
              ref={input}
              value={text}
              onChange={(e) => {
                setText(e.target.value);
                setResult(null);
              }}
              placeholder={current ? `Message ID in ${current}, or queue/ID` : "Message ID, or queue/ID"}
              autoComplete="off"
              spellCheck={false}
              aria-describedby="jump-help"
              aria-invalid={result?.kind === "error" || undefined}
            />
            <Kbd>↵</Kbd>
          </label>
          <div id="jump-help" className={s.help} aria-live="polite">
            {result?.kind === "error" && <p className={s.error}>{result.message}</p>}
            {result?.kind === "choose" && (
              <>
                <p>Message #{result.id} has been seen in more than one queue. Each queue numbers its own messages. Which one?</p>
                <ul className={s.choices}>
                  {result.queues.map((q) => (
                    <li key={q}>
                      <button type="button" onClick={() => go(q, result.id)}>
                        <span className="mono">{q}</span>
                        <span className={s.muted}>#{result.id}</span>
                      </button>
                    </li>
                  ))}
                </ul>
              </>
            )}
            {!result && <p className={s.muted}>Examples: 42, emails/42. Escape closes this.</p>}
          </div>
        </form>
      </dialog>
    </>
  );
}
