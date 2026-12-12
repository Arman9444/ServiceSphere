import { expect, test as base } from "@playwright/test";

export { expect };

interface CspViolation {
  directive: string;
  blocked: string;
  source: string;
}

/**
 * Every spec imports `test` from here. An automatic fixture records Content-Security-Policy
 * violations — both `securitypolicyviolation` DOM events and CSP console errors — on every page
 * a test opens, and fails the test if there were any.
 */
export const test = base.extend<{ cspViolations: CspViolation[] }>({
  cspViolations: [
    async ({ page }, use) => {
      const violations: CspViolation[] = [];
      await page.exposeFunction("__e2eReportCsp", (v: CspViolation) => {
        violations.push(v);
      });
      await page.addInitScript(() => {
        document.addEventListener("securitypolicyviolation", (e) => {
          const report = (window as unknown as { __e2eReportCsp?: (v: unknown) => void }).__e2eReportCsp;
          report?.({ directive: e.effectiveDirective, blocked: e.blockedURI, source: `${e.sourceFile}:${e.lineNumber}` });
        });
      });
      page.on("console", (msg) => {
        if (msg.type() === "error" && /Content Security Policy|Content-Security-Policy/i.test(msg.text())) {
          violations.push({ directive: "console", blocked: msg.text().slice(0, 300), source: msg.location().url });
        }
      });
      await use(violations);
      expect(violations, "Content-Security-Policy violations").toEqual([]);
    },
    { auto: true },
  ],
});
