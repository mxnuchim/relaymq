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

### D-017 · 2026-12-04 12:10 WAT · PROPOSED · The overview page and queue cards
- **Order, top to bottom:** the title with a count of queues and consumers seen; a strip of five totals across every queue (ready, leased, delayed, acked, dead), each a 24px ticking number under its glyph and label; the Flow panel (D-018); then a grid of queue cards (`minmax(320px, 1fr)`).
- **A queue card** holds:
  - the name in mono, with a consumer count on the right;
  - a 60-second sparkline: published in the ready colour, acked in green with a 10% fill under it, and seconds with any retry or dead letter marked as short ticks on the baseline, in the delayed or dead colour;
  - the five-second rates under it in words ("in 12/s · acked 11/s · retried 0.4/s"), so the colours are never the only key;
  - the state bar, then the five counts with glyphs.
- **A footer appears only when it is needed,** and says plainly what the tab cannot see: "3 leases were taken before this tab was watching, so their messages aren't drawn."
- **Sparklines glide:** each second the line is redrawn one step to the left and slides into place over that second (transform only, linear). With reduced motion it steps instead.
- **Physical cards:** a card lifts 2px under the pointer while a brighter edge fades in (an overlay's opacity, not a border change), and dips to 0.99 when pressed. The first six cards enter staggered by 30ms (D-012).
- **Dead counts are red text** only on `--surface`, where they pass AA (D-011).

### D-018 · 2026-12-04 12:10 WAT · PROPOSED · The flow view: lanes, trays and the language of tokens
D-002 and D-004 made concrete.
- **One lane per queue,** left to right in the order a message travels: Publishers → the queue → its consumers. At most 8 lanes, in name order; any more are named under the panel ("4 more queues are not drawn here…"), and each still has its card.
- **Publishers are one node per queue.** The broker records no producer identity, and the node's tooltip says so. It shows the publish rate.
- **The queue node** shows ready and leased counts. Under it hang two trays: **delayed**, with a ring that drains towards the soonest known backoff and a seconds countdown, and **dead**, which links to the dead letters. Failure comes back *under* the path it went out on, so "will retry" and "gave up" are places as well as colours.
- **Consumers** are chips: a dot (filled orange while holding a lease, hollow when idle, dashed and dimmed when quiet), the id in mono, and a ◐ lease count. An orange ring around the dot drains towards the soonest lease deadline. Each lane shows at most 6 rows: recently-seen consumers first, then quiet ones, each group in numeric id order. Holding a lease never reorders rows, because that flips many times a second. Overflow folds into a dashed "+N more" row, which receives its consumers' tokens and shows their total leases. Simulated consumers (`sim-*`) carry a SIM badge.
- **What each event looks like:**
  - published: a ready-coloured token glides into the queue (enter easing, 360ms); a delayed publish goes into the delayed tray instead;
  - received: an orange token travels the edge to its consumer (standard easing, 360ms);
  - acked: a green check pops at the consumer and floats up 12px as it fades;
  - nacked: the token swings back under the edges and bounces into the backoff ring on the bouncy spring, overshooting by about a third and settling;
  - lease_expired: the lease ring bursts (an orange ripple), then the same bounce;
  - dead_lettered: a red token rises a little, then drops slowly and then hard (weighty easing, 560ms) into the dead tray, and lands with a red ripple;
  - promoted: a short hop from the delayed tray up into the queue;
  - requeued: the token rises from the dead tray back into the queue;
  - lease_extended: an orange ripple at the consumer.
  Tokens fade in as they leave and fade out as they arrive, so they enter their target rather than stopping on top of it.
- **Under load (D-012's rules, applied):** at most 120 particles. An edge above 40 events/s becomes a flowing dashed stream with a rate label, and only 1 in N of its events gets a token. The panel header then says "Busy: showing a sample of tokens, as few as 1 in N". Rates on the flow all come from one one-second counter, so the flow never shows two different numbers for one thing. Events that arrive while the tab is hidden, or during catch-up, are never animated.
- **Reduced motion:** no tokens and no streams. Every active delivery edge shows its rate, the header says "Reduced motion: rates instead of moving tokens", and lease and backoff rings step once a second.
- **Hover:** hovering a lane brightens its edges. The queue node lifts like a card.
- **Accessibility:** each lane is a labelled group. The queue node is a link whose accessible name states its counts and consumers. The dead tray is a link that names its count. The canvas is `aria-hidden` and never takes pointer events.
- **Not decided here:** the per-consumer actions on the canvas (D-008) come with failure simulation.

### D-019 · 2026-12-04 12:45 WAT · PROPOSED · Numbers update at most ten times a second; motion runs every frame
Under load, every count changes every frame. Text on screen (counts, rates, sparklines, the rail) now re-renders at most every 100ms. The first change after a quiet spell still shows on the next frame, so a single curl publish is instant. The flow canvas still draws every frame. This extends D-012's rule that tickers snap above 10 changes a second: nobody can read numbers faster than that, and re-rendering them was the largest cost in the first frame-rate measurement (see LEARNINGS 2026-12-04 12:45).

### D-020 · 2026-12-04 14:19 WAT · PROPOSED · The queue page
`#/q/<name>` gives one queue its own page:
- **Header.** The name in mono. The settings as quiet mono chips (lease, attempts, backoff range, dedupe window, retention), each with a tooltip saying what it means. A thin state bar, and the five broker counts with their glyphs.
- **"Observed since" notice.** Shown only when the broker counts messages this tab has never seen move. It says when the tab started watching, how many messages that is, and that each appears the moment something happens to it. The notice is informational, not a warning, so it uses no colour.
- **Tabs.** Messages | Dead letters (with its count). The dead tab is a placeholder until m6.5.
- **Messages seen.** A virtualized list, newest message first, 36px rows. Each row shows:
  - the state (glyph in its colour, label in text colour, so the label never depends on colour);
  - `#id`, `attempt/max`;
  - the consumer: who holds it now, or muted, who held it last;
  - the live timer (`lease 4s`, `ready in 53s`);
  - when it last changed.

  The row ordering is by ID, not by activity, so rows don't jump while being read. State filter chips (a radiogroup) carry counts of the tracked messages.
- **Consumers seen.** A 300px panel: status dot (working, idle, quiet, as on the flow view), the SIM badge, then acked, nacked and expired counts, dead-on-its-watch, and last seen.
- **Payloads switch.** A real `role="switch"`; the thumb slides (transform only). It asks the broker for bodies and is remembered.

### D-021 · 2026-12-04 14:19 WAT · PROPOSED · The message drawer
Clicking a row (or arriving at `#/q/<name>/m/<id>`) opens a drawer from the right. It refines D-006 and D-007:
- **Shape.** It overlays the page: fixed below the top bar, `min(460px, 42vw)` wide (at least 360px), with a shadow to its left. The selected row stays highlighted with an orange inset edge. It slides in on the gentle spring and fades on a short tween, so it is solid well before the slide settles. It leaves at ⅔ of the medium duration. Switching messages swaps its content in place; the drawer does not leave and re-enter.
- **Focus.** The heading takes focus on open and on each new message. Escape or the × returns to the list.
- **"Now".** One sentence on where the message stands, naming the consumer and attempt, with a countdown bar for a lease or a backoff. The bar drains with one linear CSS animation per deadline (transform only), and steps once a second under reduced motion. The sentence and the bar round the same way (up to the second), so they never disagree.
- **Facts.** Attempt n of max, holder, dedupe key, last change.
- **"What happened".** The timeline. Each step shows:
  - a glyph for the state it left the message in;
  - a short label ("Delivered to worker-2");
  - the time to the millisecond;
  - `+delta` from the step before;
  - the D-007 sentence, which names the scheduled backoff or the lease that was given rather than guessing at durations.

  Notes say plainly when the story starts partway through, when older steps were dropped, or when a disconnect may have left it out of date.
- **Body.** The JSON when the tab has it. Otherwise it says why not, with a "Show payloads" button when payloads are off.
- **Unknown message.** It explains what a tab can and cannot know, and links to dead letters.

### D-022 · 2026-12-04 14:19 WAT · PROPOSED · Jump to a message
A "Jump to message" button sits in the top bar, showing its shortcut (⌘K on a Mac, Ctrl K elsewhere). ⌘K, Ctrl+K, or `/` (when no field has focus) opens a small native `<dialog>` 14vh from the top. It drops in 8px with a slight scale through `@starting-style`; under reduced motion it only fades.

It accepts `42`, `#42`, `emails/42`, `emails#42` or `emails 42`:
- A bare ID goes to the queue being viewed.
- From the overview, a bare ID goes to the one queue that has seen it. If several have, it offers a choice, since each queue numbers its own messages.
- Errors say what was wrong, in the dialog, without closing it.

Escape in the dialog closes only the dialog, never the drawer under it.

### D-023 · 2026-12-04 16:15 WAT · PROPOSED · The dead-letters tab
`#/q/<name>/dead` lists the queue's dead letters from the broker's own listing. It does not use the event stream, which never saw messages that died before the tab opened.
- **Header.** "Dead letters" with the live count, in the dead colour when above zero and muted at zero. One line explains what lands here ("when all N attempts failed", or "its only attempt") and what requeue does ("back as ready, with its attempts starting over").
- **Rows,** 40px, oldest first: the broker's order and its paging cursor. Each row shows:
  - the dead glyph;
  - `#id`, linking to what the tab saw happen to the message;
  - the cause in words ("nacked on its last attempt", "lease ran out on its last attempt");
  - the attempts;
  - the dedupe key, if any;
  - how long ago it died (the exact time in a tooltip);
  - a ghost **Body** disclosure (`aria-expanded`) and a **Requeue** button.
- **Paging.** 50 a page. "Showing N of total" and "Load 50 more" sit in the footer, and a failed load says so there, keeping what is shown.
- **Bodies on demand.** Opening a row fetches its page with `include_bodies=true`, from that row onward, and caches every body it returns. Bodies never change, so the cache survives a reload of the list.
- **Live.** A `dead_lettered` event adds its row; a `requeued` event, from anyone, removes it. A reconnect or broker restart reloads from the first page.
- **Requeue is optimistic.** The row leaves at once: it fades and slides 32px right, toward "ready", at ⅔ of the medium duration, then the rows below close the gap with a layout (transform) animation, so one thing moves at a time. Then:
  - **The broker refuses:** the row comes back where it was, and an error toast says why and that it is still dead.
  - **The broker answers `409 not_dead`** (someone else requeued it first): the row stays gone, and an info toast says it was already requeued.
  - **Keyboard focus:** it moves to the next row's Requeue button (or the previous row's, or the heading), so a keyboard user can requeue down the list.
  - **Announced** through the throttled live region.
- **Empty.** A green check, "No dead letters in {queue}", one sentence on what would land here, and the same listing as a copyable `curl`.
- **Loading.** Three placeholder rows that breathe in opacity, still under reduced motion.
- **Not offered:** "Requeue all". There is no broker endpoint for it, and doing it row by row from the browser would be slow and could only partly succeed.
- **"Observed since" notice:** shown on the Messages tab only. It is about the list of messages this tab has seen; the dead-letters list comes from the broker and is complete.

### D-024 · 2026-12-07 09:34 WAT · PROPOSED · Failure simulation runs in the browser, on a sandbox queue
Supersedes D-009 (a playground inside the broker) and carries out D-008 (break things on the canvas), with two of D-008's actions left out (below).

- **Where it runs.** In the tab, through the public API, like any client. The broker has no special case: a simulated consumer is a consumer whose id starts with `sim-`. A crash on screen is a real abandoned lease, and the redelivery you watch is the broker's real recovery. This keeps the binary free of demo code (pillar 1) and makes the demo honest (pillar 4).
- **Only the `sandbox` queue.** Simulations never touch another queue, so they can never ack real work. The simulator creates `sandbox` if it is missing, with short timings so failures play out in seconds: a 5s lease, 3 attempts, and backoff from 1s to 8s. An existing `sandbox` keeps its settings.
- **The panel** docks as a third grid column, 360px wide. It is not a dialog, so the flow stays in view while you change things. It enters with the drawer's motion (gentle spring for the slide, short tween for the fade), the heading takes focus, and Escape closes it and returns focus to the opener. It holds:
  - a SIMULATED badge and one sentence on what it does;
  - a run bar: Start, or "Running for m:ss" with a beating orange dot and Stop;
  - four scenarios as a pressed-state button group: Healthy, Flaky (30% fail), Overloaded (60/s into 2 slow consumers) and Drain (no publishing, 6 fast consumers). One sentence under them says what the chosen one does; a hand-tuned mix says "Your own mix";
  - four sliders, each with the value written beside the label and in words for screen readers: publish rate (0–100/s), consumers (0–10), work per message (50ms–5s on uneven stops) and failure rate (0–100% in 5s). The hints tie each to the queue: the lease length, and the attempts before a dead letter;
  - the consumer list (two lines each: id and counts, then what it is doing), with Slow (a pressed toggle) and Crash, or Restart once crashed;
  - running totals: published, acked, failed, extended, abandoned, lost, plus the achieved rates. These can fall short of the settings and are shown, not hidden;
  - a footnote: closing the tab stops the simulation, and what its consumers hold is given back.
- **On the canvas** (D-008), a simulated consumer that this tab runs is a button. It opens a menu: Crash it, Make it slow or Back to normal speed, and Restart it once crashed. Each item has a one-line consequence ("The broker redelivers in 5s").
  - The menu is a native `popover` in the top layer, so the flow's paint containment cannot clip it. It sits to the left of the chip, follows it on scroll, and closes when the chip leaves the viewport.
  - It is fully keyboard-operable: arrows, Home and End; Escape and Tab close it, and focus returns to the chip.
  - The chip shows its mode in words: "crashed" with an ✕ on a dead-dim fill, or "slow" with the turtle icon in the delayed colour. Colour is never the only signal.
  - Simulated consumers from another tab or an earlier visit are drawn like any other consumer. They still carry SIM, but have no menu.
- **Top bar.** "Simulate" is a primary button that opens and closes the panel. While a simulation runs it becomes "Simulating", secondary, with the beating dot, so a running simulation is visible from anywhere.
- **Room for the flow.** While the panel is open below 1500px, the queue rail is hidden, because the flow needs at least 840px to show its consumers. The rail's links are all on the overview too. The flow's minimum width drops from 900 to 840 for the same reason. The message drawer and the toasts move left by the panel's width.
- **Leaving.** On `pagehide`, every lease the tab holds is nacked with `fetch` `keepalive`, so nothing sits leased until its lease runs out. That includes leases a crashed consumer abandoned.
- **The next visit.** If a run ended because its tab went away, the overview (and the panel) shows a notice:
  - when it stopped;
  - how many messages it gave back, or that its tab vanished without a goodbye, so any leases come back on their own;
  - that the messages in `sandbox` are leftovers waiting for a consumer, not a stuck queue.
  
  Its actions are Drain it, Resume simulation and Dismiss. A run stopped by hand leaves nothing to explain.
- **One run at a time.** A tab sees another tab's run through a heartbeat in localStorage, and says so instead of starting a second run with the same consumer names. A tab that dies without a goodbye is presumed gone after 6s without a heartbeat.
- **Left out, with reasons.** D-008's "pause the queue" and "restart the broker" have no broker endpoint. Adding a pause or a remote restart to the API for a demo would grow the API surface that the zustand-sized north star keeps small. A real restart is one `Ctrl-C` away, and the UI already explains one when it happens.
- **Not built:** a simulated producer per consumer, and naming producers. Producers are anonymous on the wire, so the flow shows one "Publishers" node.

### D-025 · 2026-12-07 09:58 WAT · PROPOSED · Accessible names come from what is on screen; reduced motion has no moving parts at all
Found by the m6.7 audits (axe and a reduced-motion check in `web/e2e/a11y.spec.ts`).

- **Names are built from visible text.** A control whose name differs from its words breaks voice control: the user says what they see, and nothing matches (WCAG 2.5.3, Label in Name). So the flow's queue node, its dead tray and the simulated consumer chips have no `aria-label`. Their name is their visible content in the same order, with the rest added as screen-reader-only text: "emails: 8 ready, 1 leased, 1 delayed, 0 dead; 2 consumers seen. Open the queue." The same rule applies to every new control.
- **A scrollable code line is focusable.** The one-line curl in the empty state scrolls sideways on narrow screens, so it takes a Tab stop, and keyboard users can scroll it.
- **Reduced motion, completed.** Under `prefers-reduced-motion`, nothing changes position or size, including three things the first version missed:
  - the connection pill's halo is a fixed ring that pulses only in opacity;
  - a token's dot on the flow changes colour without a transition;
  - the canvas menu opens with a fade and no slide (its `@starting-style` also has to drop the transform).

  Spinners still turn (D-012).
- **Consumer rows in the simulation panel** keep the name and the tally whole. When the row is narrow, the tally moves under the name instead of either breaking mid-word.

### D-026 · 2026-12-12 08:48 WAT · PROPOSED · The broker greets a person at a terminal with a banner
Manuchim started the broker and could not tell it was running: the only output was a `key=value` log line.

- **At a terminal** (stderr is a TTY), startup prints a short banner after the port is open:
  - an orange `●` (xterm-256 colour 208, the nearest palette colour to `--accent`), then "RelayMQ is running" in bold and the version, dimmed;
  - Open: the UI's URL, in bold. A listener on every interface prints as `localhost`, and the port is the real one;
  - API: the URL plus `/v1`;
  - Data: the data dir with "(kept across restarts)", or, in memory, "in memory: everything is lost when it stops" in yellow;
  - "Press Ctrl-C to stop.", dimmed.

  Ctrl-C then prints "Stopping…" and "Stopped." Labels are dimmed and values are plain, so the eye lands on the URL.
- **No emoji.** The `●` matches the UI's live dot and has the same width in every terminal font, while emoji widths vary.
- **Colour is never the only signal.** Every line reads the same without colour. `NO_COLOR` (any value) or `TERM=dumb` turns colour off.
- **Not at a terminal** (a file, a pipe, systemd, Docker), output is unchanged: one slog line per event, which is what log tools parse.

### D-027 · 2026-12-12 09:06 WAT · PROPOSED · After a simulation, the sandbox can be removed; a crash says what it abandoned
Manuchim started a simulation from an empty broker and could not get back to "No queues yet".

- **Remove the sandbox.** Once a simulation has stopped and `sandbox` still exists, the panel shows one sentence under the run bar: "The sandbox queue stays on the broker after a run. It holds N messages. Remove it to leave the broker as it was." Below it is a secondary button with a new `trash` icon, "Remove sandbox queue".
  - It is not offered while a simulation runs, because the simulation would publish the queue back at once.
  - Removing closes the panel and toasts "Removed the sandbox queue". The `queue_deleted` event takes the queue off every screen, so an empty broker shows "No queues yet" again.
  - There is no confirmation step: it deletes only simulated data, and the label says exactly what it does.
- **The leftover notice** (an earlier visit's simulation) gains "Remove it" beside Drain it, Resume and Dismiss.
- **A crashed consumer says what it abandoned.** "Crashed, and abandoned its lease on #42", or "Crashed while waiting for work, so it held nothing". It used to claim an abandoned lease either way.
- **A queue deleted while its page is open** shows the existing missing-queue view, with a link back to the overview.
- **Not built:** deleting other queues from the UI. That would need a confirmation step, and nobody has asked for it.

> **Note · 2026-12-12 09:44 WAT.** m7 (the npm package) adds no UI decisions. `npm/relaymq/README.md` shows the D-026 banner as `npx relaymq` prints it. The `relaymq listening` log line gained a `url=` field, which is machine output and not the banner.
