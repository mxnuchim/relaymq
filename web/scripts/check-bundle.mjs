// The initial-JS budget (INTERFACE D-012 / the m6 brief): the JavaScript a
// browser must download before first paint, gzipped, must stay under
// BUDGET_KB. "Initial" means the entry script plus anything index.html
// preloads; lazily imported chunks (Motion's feature bundle) are reported
// but not counted.
import { readFileSync, readdirSync } from "node:fs";
import { gzipSync } from "node:zlib";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

const BUDGET_KB = 150;
const dist = process.env.RELAYMQ_UI_OUT ?? fileURLToPath(new URL("../../internal/ui/dist", import.meta.url));
const html = readFileSync(join(dist, "index.html"), "utf8");
const initial = new Set([...html.matchAll(/(?:src|href)="\.\/(assets\/[^"]+\.(?:js|css))"/g)].map((m) => m[1]));

const gz = (f) => gzipSync(readFileSync(join(dist, f)), { level: 9 }).length / 1024;
let initialKB = 0;
const rows = [];
for (const f of readdirSync(join(dist, "assets"))) {
  if (!f.endsWith(".js") && !f.endsWith(".css")) continue;
  const path = `assets/${f}`;
  const kb = gz(path);
  const isInitial = initial.has(path);
  if (isInitial && f.endsWith(".js")) initialKB += kb;
  rows.push(`${isInitial ? "initial" : "lazy   "}  ${kb.toFixed(1).padStart(6)} KB gz  ${f}`);
}
console.log(rows.sort().join("\n"));
console.log(`initial JS: ${initialKB.toFixed(1)} KB gzipped (budget ${BUDGET_KB} KB)`);
if (initialKB > BUDGET_KB) {
  console.error(`over budget by ${(initialKB - BUDGET_KB).toFixed(1)} KB`);
  process.exit(1);
}
