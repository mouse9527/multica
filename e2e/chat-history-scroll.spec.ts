/**
 * E2E (mouse9527/multica fork, M-360): reading history in a chat keeps the
 * row being read in place.
 *
 * Real Virtuoso in a real browser, which the jsdom suites cannot give: after
 * the reader drags the scrollbar to the top, the older page lands with
 * estimated row heights, and the rows are measured a moment later. Older rows
 * here are much shorter than the newest page's, so the estimate is far off;
 * the row the reader was looking at must end where it was.
 */
import "./env";
import { test, expect, type Page } from "@playwright/test";
import pg from "pg";
import { createTestApi, loginAsDefault } from "./helpers";
import type { TestApiClient } from "./fixtures";

const DATABASE_URL =
  process.env.DATABASE_URL ?? "postgres://multica:multica@localhost:5432/multica?sslmode=disable";

const OLDER = 30;
const NEWER = 50; // one page

/** Screen offset of a chat row inside the list's scroller. */
async function rowOffset(page: Page, key: string): Promise<number | null> {
  return page.evaluate((k) => {
    const row = Array.from(document.querySelectorAll<HTMLElement>("[data-chat-row-key]")).find(
      (el) => el.dataset.chatRowKey === k,
    );
    const scroller = row?.closest<HTMLElement>("[data-tab-scroll-root]");
    if (!row || !scroller) return null;
    return row.getBoundingClientRect().top - scroller.getBoundingClientRect().top;
  }, key);
}

test.describe("Chat history scrolling", () => {
  let api: TestApiClient;
  let pgClient: pg.Client;
  let sessionId: string | null = null;
  let agentId: string | null = null;
  let runtimeId: string | null = null;

  test.beforeEach(async () => {
    api = await createTestApi();
    pgClient = new pg.Client(DATABASE_URL);
    await pgClient.connect();
  });

  test.afterEach(async () => {
    try {
      if (sessionId) await pgClient.query(`DELETE FROM chat_message WHERE chat_session_id = $1`, [sessionId]);
      if (sessionId) await pgClient.query(`DELETE FROM chat_session WHERE id = $1`, [sessionId]);
      if (agentId) await pgClient.query(`DELETE FROM agent WHERE id = $1`, [agentId]);
      if (runtimeId) await pgClient.query(`DELETE FROM agent_runtime WHERE id = $1`, [runtimeId]);
    } finally {
      await pgClient.end();
      sessionId = null;
      agentId = null;
      runtimeId = null;
      await api.cleanup();
    }
  });

  test("the row being read stays put when an older page loaded at the top settles", async ({ page }) => {
    test.setTimeout(120_000);
    await page.setViewportSize({ width: 1280, height: 800 });
    const slug = await loginAsDefault(page);

    const ws = (await api.getWorkspaces()).find((w) => w.slug === slug)!;
    const user = await pgClient.query(`SELECT id FROM "user" WHERE email = $1 LIMIT 1`, [api.getEmail()]);
    const userId = user.rows[0].id as string;
    runtimeId = (
      await pgClient.query(
        `INSERT INTO agent_runtime (workspace_id, daemon_id, name, runtime_mode, provider, status, device_info, metadata, last_seen_at)
         VALUES ($1, NULL, $2, 'cloud', 'e2e_chat_runtime', 'online', 'E2E chat runtime', '{}'::jsonb, now())
         RETURNING id`,
        [ws.id, `e2e history runtime ${Date.now()}`],
      )
    ).rows[0].id as string;
    agentId = (
      await pgClient.query(
        `INSERT INTO agent (workspace_id, name, description, runtime_mode, runtime_config, runtime_id, visibility, max_concurrent_tasks, owner_id)
         VALUES ($1, $2, '', 'cloud', '{}'::jsonb, $3, 'workspace', 1, $4)
         RETURNING id`,
        [ws.id, `E2E History Agent ${Date.now()}`, runtimeId, userId],
      )
    ).rows[0].id as string;
    sessionId = (
      await pgClient.query(
        `INSERT INTO chat_session (workspace_id, agent_id, creator_id, title, status, explicitly_created_at)
         VALUES ($1, $2, $3, 'E2E History Scroll', 'active', now())
         RETURNING id`,
        [ws.id, agentId, userId],
      )
    ).rows[0].id as string;
    // Older messages are one line; the newest page's are long, so the list
    // estimates the older rows far taller than they measure.
    const inserted = await pgClient.query<{ id: string; content: string }>(
      `INSERT INTO chat_message (chat_session_id, role, content, created_at)
       SELECT $1,
              CASE WHEN g % 2 = 0 THEN 'user' ELSE 'assistant' END,
              CASE WHEN g <= $2 THEN 'Older message ' || g
                   ELSE 'Newer message ' || g || E'\\n\\n' || repeat('A long paragraph that wraps across several lines of the chat column. ', 12)
              END,
              now() - ((1000 - g) * interval '1 minute')
       FROM generate_series(1, $3::int) AS g
       RETURNING id::text, content`,
      [sessionId, OLDER, OLDER + NEWER],
    );
    const firstNewer = inserted.rows.find((r) => r.content.startsWith(`Newer message ${OLDER + 1}\n`))!;

    await page.goto(`/${slug}/chat?session=${sessionId}`, { waitUntil: "domcontentloaded" });
    // The innermost scroll root around the rows is the chat list's own scroller.
    const list = page
      .locator("[data-tab-scroll-root]", { has: page.locator("[data-chat-row-key]") })
      .last();
    await expect(list).toBeVisible({ timeout: 30_000 });
    await expect(list).not.toHaveClass(/\binvisible\b/, { timeout: 15_000 });

    const olderPage = page.waitForResponse(
      (res) => res.url().includes(`/api/chat/sessions/${sessionId}/messages`) && res.url().includes("before_id="),
    );
    // The reader drags the scrollbar to the top: the button stays down until the
    // list has scrolled.
    await list.evaluate(async (el) => {
      el.dispatchEvent(new MouseEvent("mousedown", { bubbles: true }));
      el.scrollTop = 0;
      await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
      window.dispatchEvent(new MouseEvent("mouseup"));
    });
    const before = await rowOffset(page, firstNewer.id);
    expect(before).not.toBeNull();

    await olderPage;
    // Rows are measured a little after they land; give it well past that.
    await page.waitForTimeout(1_500);

    const after = await rowOffset(page, firstNewer.id);
    expect(after).not.toBeNull();
    expect(Math.abs(after! - before!)).toBeLessThanOrEqual(2);
  });
});
