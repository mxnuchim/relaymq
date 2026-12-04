// The single source of every design token in the UI.
//
// scripts/gen-tokens.mjs turns this file into src/tokens/tokens.css (CSS
// custom properties), and TypeScript imports it directly for the values the
// canvas and Motion need. journal/INTERFACE.md's "Current tokens" block is
// kept in sync by hand, and a unit test fails if tokens.css is stale.
//
// Plain data only: Node runs this file with type stripping, so it must not
// use TypeScript features that need compiling (enums, namespaces).

export const color = {
  // Surfaces: black, layered (D-001).
  bg: "#0A0A0A",
  surface: "#121212",
  surface2: "#1A1A1A",
  surface3: "#222222",
  border: "#262626",
  borderStrong: "#363636",
  text: "#F5F5F5",
  textMuted: "#8A8A8A",

  // Brand: orange carries meaning (D-005), never decoration.
  accent: "#FF6A00",
  accentHover: "#FF8533",
  accentDim: "rgba(255,106,0,0.14)",
  accentInk: "#0A0A0A", // text on an orange fill

  // Message states (D-004, confirmed D-011).
  stateReady: "#D4D4D4",
  stateInflight: "#FF6A00",
  stateAcked: "#3FB950",
  stateDelayed: "#7C8CFF",
  stateDead: "#F04438",

  // The same five at low alpha, for fills behind glyphs and bars.
  stateReadyDim: "rgba(212,212,212,0.12)",
  stateInflightDim: "rgba(255,106,0,0.14)",
  stateAckedDim: "rgba(63,185,80,0.14)",
  stateDelayedDim: "rgba(124,140,255,0.16)",
  stateDeadDim: "rgba(240,68,56,0.16)",

  focus: "#FF8533",
} as const;

export const font = {
  // Fontsource registers the variable fonts under these family names.
  ui: '"Geist Variable", "Geist", system-ui, -apple-system, sans-serif',
  mono: '"Geist Mono Variable", "Geist Mono", ui-monospace, SFMono-Regular, Menlo, monospace',
} as const;

// Type scale in px. 13 is the body size: this is a dense tool, read at a desk.
export const text = {
  xs: 11,
  sm: 12,
  md: 13,
  lg: 15,
  xl: 18,
  "2xl": 24,
  "3xl": 32,
} as const;

export const radius = {
  sm: 6,
  md: 8, // the INTERFACE --radius
  lg: 12,
  pill: 999,
} as const;

// 4px grid.
export const space = {
  1: 4,
  2: 8,
  3: 12,
  4: 16,
  5: 20,
  6: 24,
  8: 32,
  10: 40,
  12: 48,
} as const;

// The motion system (INTERFACE D-012). Every animation in the UI uses these
// and nothing else.
export const duration = {
  micro: 120, // hover, press, focus
  small: 180, // a value or state changing in place
  medium: 240, // panels, drawers, entering content
  large: 360, // travel: a token moving between nodes
  weighty: 560, // dead-lettering: the one deliberately slow exit
} as const;

export const ease = {
  // Most things: quick out of the gate, long gentle settle.
  standard: [0.2, 0, 0, 1],
  // Entering: decelerate into place.
  enter: [0.05, 0.7, 0.1, 1],
  // Exiting: accelerate away; exits are shorter than enters.
  exit: [0.3, 0, 0.8, 0.15],
  // Falling under weight: slow start, hard finish (the dead-letter drop).
  weighty: [0.6, 0, 0.9, 0.4],
} as const;

// Spring presets for physical motion (Motion's stiffness/damping/mass).
export const spring = {
  snappy: { stiffness: 520, damping: 40, mass: 1 }, // press, toggle, layout
  gentle: { stiffness: 260, damping: 32, mass: 1 }, // drawers, cards
  bouncy: { stiffness: 380, damping: 14, mass: 1 }, // the nack bounce
} as const;

// Choreography limits. These are rules the code enforces, not suggestions.
export const choreography = {
  staggerMs: 30, // between items entering together
  staggerMaxItems: 6, // beyond this, the rest enter together
  exitScale: 2 / 3, // exits take two thirds of the matching enter duration
  maxParticles: 120, // particles alive at once on the topology canvas
  edgeStreamRate: 40, // events/s on one edge above which it shows a stream, not dots
  tickerMaxRate: 10, // number updates/s above which tickers stop tweening
} as const;

export const z = {
  base: 0,
  rail: 10,
  topbar: 20,
  drawer: 30,
  overlay: 40,
  toast: 50,
} as const;

export const tokens = { color, font, text, radius, space, duration, ease, spring, choreography, z };
