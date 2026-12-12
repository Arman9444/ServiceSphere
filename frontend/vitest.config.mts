import react from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";

export default defineConfig({
  plugins: [react()],
  resolve: { tsconfigPaths: true },
  test: {
    environment: "jsdom",
    globals: false,
    setupFiles: ["./vitest.setup.ts"],
    include: ["src/**/*.test.{ts,tsx}"],
    // Playwright specs (e2e/) run in a real browser via `npm run test:e2e`, never under Vitest.
    exclude: ["**/node_modules/**", "e2e/**", ".next/**"],
    css: false,
  },
});
