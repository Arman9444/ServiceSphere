import { expect, test } from "./fixtures";
import { SERVICE, storageStateFor } from "./support";

/**
 * Security headers on HTML responses, and proof that the Content-Security-Policy does not
 * break what the app needs (fonts, same-origin /uploads, charts, SSE). Every test in the
 * suite additionally fails on any CSP violation (see fixtures.ts).
 */

const EXPECTED_DIRECTIVES = [
  "default-src 'self'",
  "script-src 'self' 'unsafe-inline'",
  "style-src 'self' 'unsafe-inline'",
  "img-src 'self' data: blob:",
  "font-src 'self' data:",
  "connect-src 'self'",
  "frame-ancestors 'none'",
  "base-uri 'self'",
  "form-action 'self'",
  "object-src 'none'",
];

for (const path of ["/", "/login", `/services/${SERVICE.slug}`, "/help"]) {
  test(`${path} is served with the security headers`, async ({ page }) => {
    const res = await page.goto(path);
    expect(res?.ok()).toBeTruthy();
    const h = res!.headers();
    const csp = h["content-security-policy"] ?? "";
    const directives = csp.split(";").map((d) => d.trim()).filter(Boolean);
    for (const d of EXPECTED_DIRECTIVES) expect(directives, `CSP: ${csp}`).toContain(d);
    // Production builds never allow eval.
    expect(csp).not.toContain("unsafe-eval");
    expect(h["x-content-type-options"]).toBe("nosniff");
    expect(h["referrer-policy"]).toBe("strict-origin-when-cross-origin");
    expect(h["x-frame-options"]).toBe("DENY");
    expect(h["permissions-policy"]).toBe("camera=(), microphone=(), geolocation=()");
  });
}

test("self-hosted fonts load under the CSP", async ({ page }) => {
  await page.goto("/");
  await expect(page.getByRole("heading", { level: 1, name: /Find services/ })).toBeVisible();
  const fonts = await page.evaluate(async () => {
    await document.fonts.ready;
    return Array.from(document.fonts).map((f) => ({ family: f.family, status: f.status }));
  });
  // next/font's "<Family> Fallback" faces are size-adjusted aliases of a local system font
  // (src: local(Arial)); they are not downloaded, and hosts without that font (e.g. Linux CI)
  // report them as "error". Only the self-hosted web fonts must load.
  const selfHosted = fonts.filter((f) => !f.family.endsWith(" Fallback"));
  expect(selfHosted.filter((f) => f.status === "error"), JSON.stringify(fonts)).toEqual([]);
  expect(fonts.some((f) => f.status === "loaded")).toBeTruthy();
});

test("same-origin /uploads images are allowed by the CSP", async ({ page }) => {
  // The seeded demo data has no uploaded files, so probe the path itself: the request must
  // leave the browser (not be blocked by img-src) and be answered by the API via the rewrite.
  await page.goto("/");
  const probe = page.waitForResponse((r) => new URL(r.url()).pathname === "/uploads/public/e2e-csp-probe.png");
  await page.evaluate(() => {
    const img = document.createElement("img");
    img.alt = "";
    img.src = "/uploads/public/e2e-csp-probe.png";
    document.body.appendChild(img);
  });
  const res = await probe;
  expect([200, 404]).toContain(res.status());
});

test.describe("signed in", () => {
  test.use({ storageState: storageStateFor("provider") });
  test("charts render under the CSP (provider analytics)", async ({ page }) => {
    await page.goto("/provider/analytics");
    const chart = page.getByRole("figure", { name: /dashed line is the forecast/ });
    await expect(chart.locator("svg.recharts-surface").first()).toBeVisible();
    await expect(chart.locator("path.recharts-curve").first()).toBeAttached();
  });
});
