import AxeBuilder from "@axe-core/playwright";
import { expect, type Page, type TestInfo } from "@playwright/test";
import path from "node:path";

/** Seeded demo password (local demo database only); override with E2E_DEMO_PASSWORD. */
export const DEMO_PASSWORD = process.env.E2E_DEMO_PASSWORD ?? "ServiceSphere#2026";
/** Seeded demo accounts (see the backend seed documentation). */
export const ACCOUNTS = {
  customer: "ayesha@demo.servicesphere.local",
  provider: "coolbreeze@demo.servicesphere.local",
  admin: "admin@demo.servicesphere.local",
} as const;
export type DemoRole = keyof typeof ACCOUNTS;

/** Cookie jars written by auth.setup.ts. */
export const storageStateFor = (role: DemoRole) => path.join(__dirname, ".auth", `${role}.json`);

/** A seeded, bookable on-site listing of the CoolBreeze demo provider. */
export const SERVICE = {
  slug: "coolbreeze-ac-care-ac-inspection-repair",
  title: "AC Inspection & Repair",
  provider: "CoolBreeze AC Care",
};

/**
 * Calls the API through the Next origin with the page's cookies, adding the double-submit
 * CSRF header for writes. Used only for cleanup (cancel a booking, delete a conversation).
 */
export async function apiWrite(page: Page, method: "POST" | "DELETE", url: string, data?: unknown) {
  const cookies = await page.context().cookies();
  const csrf = cookies.find((c) => c.name === "ss_csrf")?.value ?? "";
  const res = await page.request.fetch(url, {
    method,
    data,
    headers: { "X-CSRF-Token": decodeURIComponent(csrf) },
  });
  return res;
}

/** Waits until loading placeholders are gone so checks run against real content. */
export async function waitForContent(page: Page) {
  await expect(page.locator(".skeleton")).toHaveCount(0);
  await expect(page.locator('[aria-busy="true"]')).toHaveCount(0);
  await expect(page.getByText(/Checking your session/)).toHaveCount(0);
}

/**
 * Runs axe-core (all rules) and fails on `serious` or `critical` violations. The full
 * report is attached to the test either way.
 */
export async function expectNoSeriousA11yViolations(page: Page, testInfo: TestInfo, name: string) {
  // Let entrance animations finish: a card caught mid fade-in has a blended (lower)
  // text contrast that the settled page does not have. Infinite loops are skipped.
  await page.evaluate(() =>
    Promise.all(
      document
        .getAnimations()
        .filter((a) => a.effect?.getComputedTiming().iterations !== Infinity)
        .map((a) => a.finished.catch(() => undefined)),
    ),
  );
  // Motion may drive opacity from JavaScript instead of the Web Animations API, so also
  // wait until inline opacities stop changing between two samples (decorative elements
  // with a fixed partial opacity are fine; only moving values mean "still fading").
  let previous = "";
  await expect
    .poll(
      async () => {
        const current = await page.evaluate(() =>
          Array.from(document.querySelectorAll("[style*='opacity']"))
            // Decorative, continuously animated graphics (SVG, aria-hidden) never settle and
            // carry no text, so they do not affect contrast results.
            .filter((el) => el instanceof HTMLElement && !el.closest("[aria-hidden='true']"))
            .map((el) => getComputedStyle(el).opacity)
            .join(","),
        );
        const settled = current === previous;
        previous = current;
        return settled;
      },
      { message: "elements still fading in", intervals: [200, 200, 300, 500] },
    )
    .toBe(true);
  const results = await new AxeBuilder({ page }).analyze();
  await testInfo.attach(`axe-${name}.json`, { body: JSON.stringify(results.violations, null, 2), contentType: "application/json" });
  const blocking = results.violations.filter((v) => v.impact === "serious" || v.impact === "critical");
  const summary = blocking.map((v) => ({
    rule: v.id,
    impact: v.impact,
    help: v.help,
    nodes: v.nodes.slice(0, 5).map((n) => ({ target: n.target.join(" "), summary: n.failureSummary?.split("\n").slice(0, 3).join(" | ") })),
  }));
  expect(summary, `serious/critical axe violations on ${name}`).toEqual([]);
}

/** document.scrollWidth must not exceed the viewport; lists the widest offenders otherwise. */
export async function expectNoHorizontalOverflow(page: Page, name: string) {
  const report = await page.evaluate(() => {
    const vw = window.innerWidth;
    const offenders: { el: string; right: number; width: number }[] = [];
    // Content inside a clipping/scrolling ancestor (e.g. a swipeable date strip) is fine.
    const clipped = (el: HTMLElement) => {
      for (let p = el.parentElement; p && p !== document.body; p = p.parentElement) {
        if (getComputedStyle(p).overflowX !== "visible") return true;
      }
      return false;
    };
    for (const el of Array.from(document.querySelectorAll<HTMLElement>("body *"))) {
      const r = el.getBoundingClientRect();
      if (r.width === 0 || r.height === 0) continue;
      if ((r.right > vw + 0.5 || r.left < -0.5) && !clipped(el)) {
        const cls = typeof el.className === "string" ? el.className.split(/\s+/).slice(0, 4).join(".") : "";
        offenders.push({ el: `${el.tagName.toLowerCase()}${el.id ? `#${el.id}` : ""}${cls ? `.${cls}` : ""}`, right: Math.round(r.right), width: Math.round(r.width) });
      }
    }
    return {
      innerWidth: vw,
      scrollWidth: document.documentElement.scrollWidth,
      offenders: offenders.sort((a, b) => b.right - a.right).slice(0, 8),
    };
  });
  expect(report.scrollWidth, `${name}: horizontal overflow (viewport ${report.innerWidth}px). Elements past the edge: ${JSON.stringify(report.offenders)}`).toBeLessThanOrEqual(report.innerWidth);
}
