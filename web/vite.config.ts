/// <reference types="vitest/config" />
import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// The broker the dev server talks to. Override with RELAYMQ_URL to point the
// UI at a broker on another port.
const broker = process.env.RELAYMQ_URL ?? "http://localhost:7070";

export default defineConfig({
  plugins: [react()],
  // Relative asset URLs: the binary serves the app at "/", but nothing here
  // should care where it is mounted.
  base: "./",
  build: {
    // The Go binary embeds this directory (internal/ui/embed.go). It is
    // committed so `go build` never needs Node; `make ui-check` fails when
    // it is stale.
    outDir: process.env.RELAYMQ_UI_OUT ?? "../internal/ui/dist",
    emptyOutDir: true,
    target: "es2022",
    assetsDir: "assets",
    // Source maps would double the embedded size for no runtime benefit.
    sourcemap: false,
    reportCompressedSize: false,
  },
  server: {
    port: 5173,
    strictPort: true,
    proxy: {
      // The dev server proxies the API, including the SSE stream, so the
      // app is same-origin in development exactly as it is in production.
      "/v1": { target: broker, changeOrigin: false },
      "/healthz": { target: broker, changeOrigin: false },
    },
  },
  test: {
    include: ["src/**/*.test.{ts,tsx}", "scripts/**/*.test.ts"],
    environment: "node",
  },
});
