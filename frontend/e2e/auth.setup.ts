import { expect, test as setup } from "@playwright/test";
import { ACCOUNTS, DEMO_PASSWORD, storageStateFor, type DemoRole } from "./support";

/**
 * Signs each demo account in once through the real API (via the Next /api rewrite, so the
 * cookies belong to the app origin) and stores the cookie jar for the role-specific specs.
 * One login per role keeps the suite well under the API's auth rate limit.
 */
for (const role of Object.keys(ACCOUNTS) as DemoRole[]) {
  setup(`sign in as ${role}`, async ({ request }) => {
    const csrf = await request.get("/api/v1/auth/csrf");
    expect(csrf.ok(), `GET /auth/csrf → ${csrf.status()}`).toBeTruthy();
    const token = (await csrf.json()).data.csrf_token as string;

    const login = await request.post("/api/v1/auth/login", {
      data: { email: ACCOUNTS[role], password: DEMO_PASSWORD },
      headers: { "X-CSRF-Token": token },
    });
    expect(login.status(), `POST /auth/login (${role}) → ${await login.text()}`).toBe(200);
    expect((await login.json()).data.user.role).toBe(role);

    await request.storageState({ path: storageStateFor(role) });
  });
}
