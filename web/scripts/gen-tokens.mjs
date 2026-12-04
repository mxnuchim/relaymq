// Generates src/tokens/tokens.css from src/tokens/tokens.ts, the single
// source of design tokens. Run by `npm run build`; `--check` exits non-zero
// if the committed CSS is out of date.
import { readFileSync, writeFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { renderTokensCSS } from "./tokens-css.mjs";

const out = fileURLToPath(new URL("../src/tokens/tokens.css", import.meta.url));
const css = await renderTokensCSS();

if (process.argv.includes("--check")) {
  const current = readFileSync(out, "utf8");
  if (current !== css) {
    console.error("src/tokens/tokens.css is stale: run `npm run tokens`.");
    process.exit(1);
  }
} else {
  writeFileSync(out, css);
}
