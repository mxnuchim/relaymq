import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { color } from "./tokens";
// @ts-expect-error -- a plain .mjs module shared with the generator script
import { renderTokensCSS } from "../../scripts/tokens-css.mjs";

describe("tokens.css", () => {
  it("is exactly what tokens.ts generates (run `npm run tokens` if not)", async () => {
    const committed = readFileSync(new URL("./tokens.css", import.meta.url), "utf8");
    expect(committed).toBe(await renderTokensCSS());
  });
});

// WCAG 2.2 contrast, computed rather than eyeballed.
function luminance(hex: string): number {
  const n = parseInt(hex.slice(1), 16);
  const ch = [(n >> 16) & 255, (n >> 8) & 255, n & 255].map((v) => {
    const c = v / 255;
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * ch[0]! + 0.7152 * ch[1]! + 0.0722 * ch[2]!;
}
export function contrast(a: string, b: string): number {
  const [x, y] = [luminance(a), luminance(b)].sort((p, q) => q - p);
  return (x! + 0.05) / (y! + 0.05);
}

describe("contrast on the black surfaces (WCAG 2.2 AA)", () => {
  // Text: 4.5:1. Every pair the UI actually uses for text is listed.
  const text: [string, string, string, string][] = [
    ["text", color.text, "surface-3", color.surface3],
    ["text-muted", color.textMuted, "bg", color.bg],
    ["text-muted", color.textMuted, "surface", color.surface],
    ["text-muted", color.textMuted, "surface-2", color.surface2],
    ["accent-ink on accent", color.accentInk, "accent", color.accent],
    ["accent", color.accent, "surface-2", color.surface2],
    ["state-ready", color.stateReady, "surface-2", color.surface2],
    ["state-inflight", color.stateInflight, "surface-2", color.surface2],
    ["state-acked", color.stateAcked, "surface-2", color.surface2],
    ["state-delayed", color.stateDelayed, "surface-2", color.surface2],
    // Dead-coloured text is kept off surface-2 and surface-3 (INTERFACE D-011).
    ["state-dead", color.stateDead, "bg", color.bg],
    ["state-dead", color.stateDead, "surface", color.surface],
  ];
  for (const [fg, fgHex, bg, bgHex] of text) {
    it(`${fg} text on ${bg} is at least 4.5:1`, () => {
      const got = contrast(fgHex, bgHex);
      expect(got, `${fg} (${fgHex}) on ${bg} (${bgHex}) is ${got.toFixed(2)}:1, want ≥ 4.5`).toBeGreaterThanOrEqual(4.5);
    });
  }

  // Graphics (glyphs, bars, focus ring): 3:1, on every surface.
  const surfaces = { bg: color.bg, surface: color.surface, "surface-2": color.surface2, "surface-3": color.surface3 };
  const graphics = {
    "state-ready": color.stateReady,
    "state-inflight": color.stateInflight,
    "state-acked": color.stateAcked,
    "state-delayed": color.stateDelayed,
    "state-dead": color.stateDead,
    focus: color.focus,
  };
  for (const [g, gHex] of Object.entries(graphics)) {
    for (const [sName, sHex] of Object.entries(surfaces)) {
      it(`${g} graphics on ${sName} are at least 3:1`, () => {
        const got = contrast(gHex, sHex);
        expect(got, `${g} (${gHex}) on ${sName} is ${got.toFixed(2)}:1, want ≥ 3`).toBeGreaterThanOrEqual(3);
      });
    }
  }
});
