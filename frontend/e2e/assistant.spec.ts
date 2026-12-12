import { expect, test } from "./fixtures";
import { apiWrite, expectNoSeriousA11yViolations, storageStateFor } from "./support";

test.use({ storageState: storageStateFor("customer") });

test("assistant streams a reply with service cards for “AC repair in Mirpur” (nothing is confirmed)", async ({ page }, testInfo) => {
  let conversationId: string | undefined;
  try {
    await page.goto("/assistant");
    await expect(page.getByRole("heading", { level: 1, name: "Describe it in your own words" })).toBeVisible();

    const createdConversation = page.waitForResponse(
      (r) => new URL(r.url()).pathname === "/api/v1/assistant/conversations" && r.request().method() === "POST",
    );
    const streamed = page.waitForResponse((r) => /\/api\/v1\/assistant\/conversations\/[^/]+\/messages$/.test(new URL(r.url()).pathname));
    await page.getByRole("textbox", { name: "Message the assistant" }).fill("AC repair in Mirpur");
    await page.getByRole("button", { name: "Send message" }).click();

    conversationId = (await (await createdConversation).json()).data.id as string;
    const stream = await streamed;
    expect(stream.status()).toBe(200);
    // Server-sent events, passed through the Next route handler without buffering.
    expect(stream.headers()["content-type"]).toContain("text/event-stream");

    const log = page.getByRole("log", { name: "Conversation" });
    await expect(log.getByText("AC repair in Mirpur", { exact: true })).toBeVisible();
    // The streamed reply: tool chip, text, and service cards from the real catalogue.
    await expect(log.getByText("Searching services")).toBeVisible();
    await expect(log.getByText(/I found \d+ matching services/)).toBeVisible();
    const cards = log.getByRole("article");
    await expect(cards.first()).toBeVisible();
    expect(await cards.count()).toBeGreaterThan(0);
    await expect(cards.first().getByRole("link")).toHaveAttribute("href", /^\/services\/[a-z0-9-]+$/);
    await expect(cards.first()).toContainText(/৳\s?[\d,]+/);
    // No language model is configured, so the reply is labelled as rules-based.
    await expect(log.getByText("Smart rules").first()).toBeVisible();
    // Streaming finished: the composer is ready again (Send instead of Stop).
    await expect(page.getByRole("button", { name: "Send message" })).toBeVisible();

    // Proposed actions (if any) are only shown — this test never presses Confirm, and nothing
    // reports as executed.
    await expect(log.getByText(/Your booking request was sent to the provider/)).toHaveCount(0);

    await test.step("the populated chat has no serious accessibility violations", async () => {
      await expectNoSeriousA11yViolations(page, testInfo, "assistant-with-reply");
    });
  } finally {
    // Remove the conversation this test created so the demo account stays as it was.
    if (conversationId) {
      const r = await apiWrite(page, "DELETE", `/api/v1/assistant/conversations/${conversationId}`);
      if (r.status() !== 204) console.warn(`clean-up: deleting conversation ${conversationId} returned ${r.status()}`);
    }
  }
});
