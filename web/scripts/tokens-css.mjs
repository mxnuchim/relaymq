// Renders the token object as CSS custom properties. Shared by the generator
// and by the unit test that checks the committed file is current.
const kebab = (s) => s.replace(/([a-z0-9])([A-Z])/g, "$1-$2").replace(/([a-z])([0-9])/g, "$1-$2").toLowerCase();

export async function renderTokensCSS() {
  const { tokens } = await import("../src/tokens/tokens.ts");
  const lines = [];
  const v = (name, value) => lines.push(`  --${name}: ${value};`);

  lines.push("  /* colour */");
  for (const [k, val] of Object.entries(tokens.color)) v(kebab(k), val);
  lines.push("  /* type */");
  v("font-ui", tokens.font.ui);
  v("font-mono", tokens.font.mono);
  for (const [k, val] of Object.entries(tokens.text)) v(`text-${k}`, `${val}px`);
  lines.push("  /* shape and space */");
  for (const [k, val] of Object.entries(tokens.radius)) v(`radius-${k}`, `${val}px`);
  v("radius", `${tokens.radius.md}px`);
  for (const [k, val] of Object.entries(tokens.space)) v(`space-${k}`, `${val}px`);
  lines.push("  /* motion (INTERFACE D-012) */");
  for (const [k, val] of Object.entries(tokens.duration)) v(`dur-${k}`, `${val}ms`);
  for (const [k, val] of Object.entries(tokens.ease)) v(`ease-${k}`, `cubic-bezier(${val.join(", ")})`);
  lines.push("  /* layers */");
  for (const [k, val] of Object.entries(tokens.z)) v(`z-${k}`, String(val));

  return (
    "/* GENERATED from src/tokens/tokens.ts by scripts/gen-tokens.mjs. Do not edit. */\n" +
    ":root {\n" +
    lines.join("\n") +
    "\n}\n\n" +
    "/* Reduced motion (INTERFACE D-012): travel and weighty motion collapse to\n" +
    "   short cross-fades rather than vanishing, so state changes still read. */\n" +
    "@media (prefers-reduced-motion: reduce) {\n" +
    "  :root {\n" +
    `    --dur-large: ${tokens.duration.micro}ms;\n` +
    `    --dur-weighty: ${tokens.duration.small}ms;\n` +
    "  }\n}\n"
  );
}
