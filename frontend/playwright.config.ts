import { defineConfig, devices } from "@playwright/test";

/**
 * Browser end-to-end + accessibility suite (`npm run test:e2e`).
 *
 * Runs against the REAL Go API — nothing is mocked. Prerequisites:
 *   - the API on API_ORIGIN (default http://localhost:8080) with the seeded demo database;
 *   - a production build: `API_ORIGIN=http://localhost:8080 npm run build` (the /api rewrites
 *     are compiled at build time).
 *
 * The `webServer` below starts the standalone build on port 3100 (or reuses a server that is
 * already listening there). Point E2E_BASE_URL at another deployment to skip it.
 */
const PORT = 3100;
const API_ORIGIN = process.env.API_ORIGIN ?? "http://localhost:8080";
const externalBaseURL = process.env.E2E_BASE_URL;
const baseURL = externalBaseURL ?? `http://127.0.0.1:${PORT}`;

export default defineConfig({
  testDir: "e2e",
  testMatch: "**/*.spec.ts",
  outputDir: "test-results",
  // Files run in parallel; tests inside one file run in order (they share demo accounts).
  fullyParallel: false,
  workers: process.env.E2E_WORKERS ? Number(process.env.E2E_WORKERS) : process.env.CI ? 1 : 3,
  forbidOnly: Boolean(process.env.CI),
  retries: process.env.CI ? 1 : 0,
  timeout: 60_000,
  expect: { timeout: 15_000 },
  reporter: [["list"], ["html", { open: "never" }]],
  use: {
    baseURL,
    trace: "retain-on-failure",
    screenshot: "only-on-failure",
    locale: "en-GB",
    timezoneId: "Asia/Dhaka",
  },
  projects: [
    // Signs the demo accounts in once and stores their cookies (e2e/.auth/*.json).
    { name: "setup", testMatch: /auth\.setup\.ts/ },
    {
      name: "desktop-chromium",
      use: { ...devices["Desktop Chrome"] },
      dependencies: ["setup"],
    },
    {
      name: "mobile-360",
      use: { ...devices["Pixel 5"], viewport: { width: 360, height: 740 } },
      dependencies: ["setup"],
    },
  ],
  webServer: externalBaseURL
    ? undefined
    : {
        // `npm run start` = node .next/standalone/server.js (build first, see above).
        command: "npm run start",
        url: baseURL,
        reuseExistingServer: true,
        timeout: 120_000,
        stdout: "ignore",
        stderr: "pipe",
        env: {
          PORT: String(PORT),
          HOSTNAME: "127.0.0.1",
          API_ORIGIN,
        },
      },
});
