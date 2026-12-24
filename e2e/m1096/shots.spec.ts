import { mkdirSync } from "node:fs";
import { expect, test } from "@playwright/test";
import pg from "pg";
import { TestApiClient } from "../fixtures";

const OUT = "m1096-shots";
const RUN = Date.now().toString(36);
const DESKTOP = { width: 1280, height: 900 };
const PHONE = { width: 390, height: 844 };

for (const [lang, locale] of [["en", "en-US"], ["zh", "zh-CN"]] as const) {
  test.describe(lang, () => {
    test.use({ locale, ignoreHTTPSErrors: true, viewport: DESKTOP });
    test(`view tools (${lang})`, async ({ page }) => {
      test.setTimeout(240_000);
      mkdirSync(OUT, { recursive: true });
      const zh = lang === "zh";
      const db = new pg.Client(process.env.DATABASE_URL!);
      await db.connect();
      const api = new TestApiClient();
      const email = `shots-${lang}-${RUN}@multica.ai`;
      await api.login(email, "Sam Owner");
      const ws = await api.ensureWorkspace(`Shots ${lang}`, `shots-${lang}-${RUN}`);
      await api.markUserOnboarded();
      const one = async (sql: string, args: unknown[]) => (await db.query(sql, args)).rows[0].id as string;
      const user = await one(`SELECT id FROM "user" WHERE email = $1`, [email]);
      const add = (name: string, config: unknown) =>
        one(`INSERT INTO workspace_mcp_server (workspace_id, name, config, created_by) VALUES ($1, $2, $3, $4) RETURNING id`,
          [ws.id, name, JSON.stringify(config), user]);
      const oauth = { type: "http", url: "https://localhost:8443/mcp", auth: { type: "oauth" } };
      const gateway = await add("gateway", oauth);
      const tracker = await add("tracker", { type: "http", url: "https://localhost:8443/plain", headers: { "X-Api-Key": "example" } });
      await add("local-files", { command: "npx", args: ["-y", "example-files"] });
      await add("reports", { type: "http", url: "https://localhost:8443/down" });
      const runtime = await one(
        `INSERT INTO agent_runtime (workspace_id, daemon_id, name, runtime_mode, provider, status, device_info, metadata, last_seen_at, owner_id)
         VALUES ($1, NULL, 'Example runtime', 'cloud', 'claude', 'online', '', '{}'::jsonb, now(), $2) RETURNING id`, [ws.id, user]);
      const agent = await one(
        `INSERT INTO agent (workspace_id, name, description, runtime_mode, runtime_config, runtime_id, visibility, max_concurrent_tasks, owner_id, mcp_config)
         VALUES ($1, 'Assistant', '', 'cloud', '{}'::jsonb, $2, 'workspace', 1, $3, $4) RETURNING id`,
        [ws.id, runtime, user, JSON.stringify({ mcpServers: { notes: { type: "http", url: "https://localhost:8443/plain" } } })]);
      for (const id of [gateway, tracker]) await db.query(`INSERT INTO agent_mcp_server (agent_id, server_id) VALUES ($1, $2)`, [agent, id]);

      await page.addInitScript((token) => localStorage.setItem("multica_token", token), api.getToken()!);
      const requests: string[] = [];
      page.on("request", (request) => { if (/\/tools$|\/mcp-tools\?/.test(request.url())) requests.push(request.url()); });
      const view = (name: string) => page.getByRole("button", { name: zh ? `查看工具：${name}` : `View tools: ${name}` });
      const counted = page.getByText(zh ? /共 8 个工具/ : /8 tools/);
      const shot = async (name: string) => {
        await page.waitForTimeout(700);
        await page.screenshot({ path: `${OUT}/${lang}-${name}.png` });
      };

      const top = (name: string) => view(name).evaluate((el) => el.closest("li")!.scrollIntoView({ block: "start" }));
      const settings = `/${ws.slug}/settings?tab=mcp`;
      await page.goto(settings);
      await expect(view("tracker")).toBeVisible({ timeout: 30_000 });
      await shot("1-settings-closed");
      expect(requests).toEqual([]);

      await view("tracker").click();
      await expect(counted).toBeVisible({ timeout: 30_000 });
      await shot("2-settings-list");
      await page.setViewportSize(PHONE);
      await top("tracker");
      await shot("2-settings-list-phone");
      const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
      expect(overflow).toBeLessThanOrEqual(0);
      await page.setViewportSize(DESKTOP);
      await view("tracker").click();
      await expect(counted).toHaveCount(0);

      for (const name of ["gateway", "local-files", "reports"]) await view(name).click();
      await expect(page.getByText(zh ? "你还没有连接这个服务器" : "you have not connected this server yet")).toBeVisible({ timeout: 30_000 });
      await expect(page.getByText(zh ? "运行时所在的电脑上启动" : "started on the runtime's machine")).toBeVisible();
      await expect(page.getByText(zh ? "连不上这个服务器" : "could not be reached")).toBeVisible({ timeout: 30_000 });
      await shot("3-settings-reasons");
      await page.setViewportSize(PHONE);
      await shot("3-settings-reasons-phone");
      await page.setViewportSize(DESKTOP);

      // Signed in, the same list reads with that sign-in.
      await page.getByRole("button", { name: zh ? "连接 gateway" : "Connect gateway" }).click();
      await page.locator("#approve").click();
      await page.waitForURL("**/settings**");
      await view("gateway").click({ timeout: 30_000 });
      await expect(page.getByText(zh ? "用你自己的登录读取" : "Read with your own sign-in")).toBeVisible({ timeout: 30_000 });
      await shot("4-settings-oauth");
      await page.setViewportSize(PHONE);
      await top("gateway");
      await shot("4-settings-oauth-phone");
      await page.setViewportSize(DESKTOP);

      await page.goto(`/${ws.slug}/agents/${agent}?view=mcp_config`);
      await view("notes").click({ timeout: 30_000 });
      await expect(counted).toBeVisible({ timeout: 30_000 });
      await shot("5-agent-list");
      await page.setViewportSize(PHONE);
      await shot("5-agent-list-phone");
      await db.end();
    });
  });
}
