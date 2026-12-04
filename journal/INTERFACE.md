# INTERFACE — design decisions for every UI we build

Read this before building or changing any UI. It is the source of truth for look, feel and interaction.

**Status meanings**
- `CONFIRMED`: Manuchim decided. Never contradict silently. To change it, add a new decision that supersedes it.
- `PROPOSED`: an agent suggested it. Use it, but flag it to Manuchim for confirmation.
- `SUPERSEDED by D-xxx`: kept for history; do not follow.

Agents add new decisions at the bottom with the next ID, and keep the **Current tokens** block in sync.
Timestamp: `TZ=Africa/Lagos date '+%Y-%m-%d %H:%M WAT'`

---

## Current tokens (living summary; must match the decisions below)

```css
:root {
  /* GENERATED in the app from web/src/tokens/tokens.ts (the single source);
     this block is kept in sync by hand. */

  /* surfaces: black, layered */
  --bg:            #0A0A0A;
  --surface:       #121212;
  --surface-2:     #1A1A1A;
  --surface-3:     #222222;  /* PROPOSED D-013: raised controls, tooltips */
  --border:        #262626;
  --border-strong: #363636;  /* PROPOSED D-013: hover and popover edges */
  --text:          #F5F5F5;
  --text-muted:    #8A8A8A;  /* 4.61:1 even on surface-3 */

  /* brand */
  --accent:       #FF6A00;  /* orange: activity + primary actions only */
  --accent-hover: #FF8533;
  --accent-dim:   rgba(255,106,0,0.14);
  --accent-ink:   #0A0A0A;  /* text on an orange fill, 6.90:1 */
  --focus:        #FF8533;  /* PROPOSED D-016 */

  /* message states (D-004, confirmed D-011). Each also has a -dim fill at ~14% alpha. */
  --state-ready:    #D4D4D4;  /* waiting in queue        ○ */
  --state-inflight: #FF6A00;  /* leased to a consumer    ◐ */
  --state-acked:    #3FB950;  /* done                    ✓ */
  --state-delayed:  #7C8CFF;  /* scheduled / retry backoff ◷ */
  --state-dead:     #F04438;  /* dead-lettered           ✕  (text: not on surface-3) */

  /* type (confirmed D-011, bundled woff2 via @fontsource-variable) */
  --font-ui:   "Geist Variable", "Geist", system-ui, sans-serif;
  --font-mono: "Geist Mono Variable", "Geist Mono", ui-monospace, monospace; /* IDs, payloads, numbers */
  --text-xs: 11px; --text-sm: 12px; --text-md: 13px (body); --text-lg: 15px;
  --text-xl: 18px; --text-2xl: 24px; --text-3xl: 32px;

  /* shape and space */
  --radius: 8px;  /* = --radius-md */
  --radius-sm: 6px; --radius-lg: 12px; --radius-pill: 999px;  /* PROPOSED D-013 */
  --space-N: 4px grid (4, 8, 12, 16, 20, 24, 32, 40, 48)

  /* motion (PROPOSED D-012) */
  --dur-micro: 120ms; --dur-small: 180ms; --dur-medium: 240ms;
  --dur-large: 360ms; --dur-weighty: 560ms;
  --ease-standard: cubic-bezier(0.2, 0, 0, 1);
  --ease-enter:    cubic-bezier(0.05, 0.7, 0.1, 1);
  --ease-exit:     cubic-bezier(0.3, 0, 0.8, 0.15);
  --ease-weighty:  cubic-bezier(0.6, 0, 0.9, 0.4);
  /* springs (TS only): snappy 520/40, gentle 260/32, bouncy 380/14 (stiffness/damping) */
}
```

---

## Decisions

### D-001 · 2026-10-26 01:37 WAT · CONFIRMED · Black and orange, dark-first
Base palette is black surfaces with orange as the brand accent. Dark mode is the primary design; a light theme is optional later.

### D-002 · 2026-10-26 01:37 WAT · CONFIRMED · Live local flow view
A localhost dashboard shows the whole setup in real time: producers → queues → consumers, with messages visibly moving. It is interactive: users can act on the system from it, not just watch.

### D-003 · 2026-10-26 01:37 WAT · PROPOSED · The broker serves its own UI
The UI is embedded in the broker binary and served on start (e.g. `http://localhost:7070`). No separate install, no build step for users. Pillar 1 applies to the UI too.

### D-004 · 2026-10-26 01:37 WAT · PROPOSED · Messages are particles; color = state
In the topology view each message (or sampled message at high throughput) is a dot travelling along edges. Its color is its lifecycle state (see tokens). Motion means flow; a stuck dot means a stuck message.

### D-005 · 2026-10-26 01:37 WAT · PROPOSED · Orange carries meaning
Orange is reserved for "in flight / happening now" and primary actions. It is never decoration. If everything is orange, nothing is.

### D-006 · 2026-10-26 01:37 WAT · PROPOSED · Every message has a timeline
Clicking any message anywhere opens its lifecycle: published → delivered (attempt 1, consumer X) → lease expired → redelivered → acked, with timestamps and durations.

### D-007 · 2026-10-26 01:37 WAT · PROPOSED · "Why" explanations in plain English
Events can explain themselves, e.g. "Redelivered because consumer `email-worker-2` held it for 30s without acking (lease timeout)." This is the learning-curve feature.

### D-008 · 2026-10-26 01:37 WAT · PROPOSED · Failure simulation lives on the canvas
Right-click (or select) a consumer or queue to: kill it, slow it down, make it fail N% of jobs, pause the queue, or restart the broker and watch recovery. Simulations are clearly labeled and reversible in one click.

### D-009 · 2026-10-26 01:37 WAT · PROPOSED · Playground mode with zero code
A first-run demo spins up simulated producers and consumers inside the broker, so the UI is alive before the user writes any code. It can be turned off with one click.

### D-010 · 2026-10-26 01:37 WAT · PROPOSED · Motion is accessible and bounded
Respect `prefers-reduced-motion` (particles become static counters). Cap rendered particles and sample at high throughput, so the UI never falls behind the broker.

### 2026-11-05 19:05 WAT · no new decisions — M0 + M1a session
No UI or visual decisions were made. This session built the Go module, the CLI skeleton and the internal/queue state machine scaffolding; it produced no user-facing surface. The tokens block above is unchanged.

### 2026-12-02 18:23 WAT · PROPOSED · Documentation diagrams follow the product tokens
The twelve SVG diagrams in `docs/diagrams/` use the token values above — `#0A0A0A` surfaces, `#FF6A00` for activity, and the D-004 message-state colours (`ready #D4D4D4`, `leased/inflight #FF6A00`, `acked #3FB950`, `delayed #7C8CFF`, `dead #F04438`) wherever they depict a message state. Each diagram carries its own background rect so it reads on both light and dark GitHub, and uses system font stacks rather than Geist, which is not available to a standalone SVG on GitHub.

Reason for recording it here: when the UI is built, its state colours must match the diagrams a reader has already learned from. If D-004 is ever changed, these files change with it.

No new interaction or component decisions — this session produced documentation and backend changes, no user-facing surface. The tokens block above is unchanged.

### D-011 · 2026-12-04 10:37 WAT · CONFIRMED (Manuchim, at the start of the UI milestone) · State colours, fonts, and the broker serving its own UI
Manuchim answered the four opening questions of milestone 6 with the recommended option each time:
- **D-004's state colours are confirmed exactly as they are:** ready `#D4D4D4`, inflight `#FF6A00`, acked `#3FB950`, delayed `#7C8CFF`, dead `#F04438`. Each is AA on `--surface` (`#121212`). Dead is the closest call (about 5:1), so dead-coloured *text* stays off `--surface-2`. Every state is also drawn with its own glyph and label, so colour is never the only signal.
- **Geist and Geist Mono are confirmed**, bundled as woff2 files inside the binary. No CDN.
- **D-003 is settled:** the broker serves its own UI at `/`, built with Vite, React and TypeScript, committed as a built bundle and embedded with `go:embed`. The API stays at `/v1`. The engineering side of these choices is recorded in `docs/DECISIONS.md` under "The UI".

### D-012 · 2026-12-04 10:54 WAT · PROPOSED · The motion system
Motion explains a state change, and every animation uses only these tokens (`web/src/tokens/tokens.ts`).
- **Durations:** micro 120ms (hover, press, focus); small 180ms (a value or state changing in place); medium 240ms (panels, drawers, entering content); large 360ms (a token travelling between nodes); weighty 560ms (dead-lettering, the one deliberately slow exit).
- **Easings:** *standard* `(0.2,0,0,1)` for most things; *enter* `(0.05,0.7,0.1,1)`, which decelerates into place; *exit* `(0.3,0,0.8,0.15)`, which accelerates away; *weighty* `(0.6,0,0.9,0.4)`, a slow start and a hard finish for the dead-letter drop.
- **Springs**, for physical motion: snappy (stiffness 520 / damping 40) for press, toggle and layout; gentle (260/32) for drawers and cards; bouncy (380/14) only for the nack bounce, where the overshoot *is* the meaning.
- **Choreography:**
  - Items entering together stagger by 30ms, for at most 6 items; the rest enter with the sixth.
  - Exits take ⅔ of the matching enter duration.
  - Enters fade and rise 4–8px; exits fade and travel in the direction the thing is going.
  - Only one layout region moves at a time.
  - Only `transform` and `opacity` are animated.
- **Under load, aggregate instead of animating each thing:**
  - At most 120 particles are alive on the topology at once.
  - An edge carrying more than 40 events/s turns into a flowing stream with a rate label, and its particles are sampled 1:N, labelled as such.
  - A number that changes more than 10 times a second snaps instead of rolling.
  - Nothing ever animates a backlog.
- **Reduced motion is its own version, not "off":**
  - Travel and weighty durations collapse to 120ms and 180ms cross-fades.
  - Motion drops transforms but keeps opacity (`reducedMotion="user"`).
  - Particles become per-edge counters.
  - Countdowns step instead of draining smoothly.
  - Spinners slow to a third of their speed.

### D-013 · 2026-12-04 10:54 WAT · PROPOSED · App shell and navigation
- **Layout:**
  - A 52px top bar holds the brand, breadcrumbs, live events/s, the Simulate button (the one primary action) and the connection pill.
  - A 248px left rail lists every queue with its waiting count, dead count and a 3px state bar.
  - The main area holds the page.
  - The shell works from 1280px wide.
- **Routes** are URL hashes, so they are linkable and need nothing from the server: `#/`, `#/q/{name}`, `#/q/{name}/m/{id}` and `#/q/{name}/dead`.
- **Surfaces** gain `--surface-3` and `--border-strong` for raised controls and hover edges. Radii are sm 6, md 8 (the original `--radius`), lg 12 for cards, and pill.
- **Honesty:** the rail's footer says when this tab started watching, and that message history starts then.

### D-014 · 2026-12-04 10:54 WAT · PROPOSED · Every state has a shape as well as a colour
ready is a hollow circle ○, leased a half-filled circle ◐, delayed a clock ◷, acked a check ✓, and dead a cross ✕. The glyphs are drawn at 10–12px in the state colour and always paired with a label or an accessible name. They read in greyscale, and to people who cannot tell the colours apart.

### D-015 · 2026-12-04 10:54 WAT · PROPOSED · The connection pill
One pill answers "can I trust these numbers right now?":
- **Live:** a white dot, with an orange halo that pulses (at most every 400ms) when events arrive.
- **Connecting / Syncing:** a spinner.
- **Catching up:** the tab was dropped for falling behind and is resyncing at once.
- **Broker restarting:** the stream said the broker was shutting down. Shows a countdown.
- **Reconnecting:** shows a countdown.
- **Unreachable:** a red dot and a red-tinted edge, with a countdown and "Retry now".

Clicking it opens the details: live since, broker start time, last disconnect and why, events received, events skipped as already counted, gaps resynced, and whether payloads are on. A broker restart, detected through `/healthz` `started_at`, gets a toast once the counts are re-read. If the broker has never been reached, the whole page becomes "Can't reach the broker" with the command to start it.

### D-016 · 2026-12-04 10:54 WAT · PROPOSED · One focus ring
A 2px `--focus` (`#FF8533`) outline with a 2px offset, on `:focus-visible` only, everywhere. Orange here marks "your keyboard is here", which is activity in the D-005 sense. It is 6.6:1 or better on every surface.
