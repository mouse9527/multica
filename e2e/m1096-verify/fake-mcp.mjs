// Throwaway fake MCP and OAuth server for an acceptance check. Not for merge.
import { readFileSync } from "node:fs";
import { createServer as createHttp } from "node:http";
import { createServer } from "node:https";

const tls = { key: readFileSync(process.argv[2]), cert: readFileSync(process.argv[3]) };
const log = [];
const state = { refresh: "ok", rejected: [] };
let serial = 0;

const read = async (req) => { let raw = ""; for await (const c of req) raw += c; return raw; };
const send = (res, status, body, headers = {}) => {
  res.writeHead(status, { "content-type": "application/json", ...headers });
  res.end(typeof body === "string" ? body : JSON.stringify(body));
};
const tool = (name, description) => ({ name, description, inputSchema: { type: "object" } });

function handler(port) {
  const ORIGIN = `https://localhost:${port}`;
  return async (req, res) => {
    const url = new URL(req.url, ORIGIN);
    const path = url.pathname;
    const raw = await read(req);
    let msg = {};
    try { msg = JSON.parse(raw); } catch { /* form or empty */ }
    log.push({ port, path, method: msg.method ?? req.method, auth: req.headers.authorization ?? "", team: req.headers["x-team"] ?? "" });

    if (path === "/.well-known/oauth-protected-resource/mcp") return send(res, 200, { resource: `${ORIGIN}/mcp`, authorization_servers: [ORIGIN] });
    if (path === "/.well-known/oauth-authorization-server") {
      return send(res, 200, {
        issuer: ORIGIN, authorization_endpoint: `${ORIGIN}/authorize`, token_endpoint: `${ORIGIN}/token`,
        registration_endpoint: `${ORIGIN}/register`, response_types_supported: ["code"],
        code_challenge_methods_supported: ["S256"], token_endpoint_auth_methods_supported: ["none"],
      });
    }
    if (path === "/register") return send(res, 201, { client_id: "verify", token_endpoint_auth_method: "none" });
    if (path === "/authorize") {
      const target = new URL(url.searchParams.get("redirect_uri"));
      target.searchParams.set("state", url.searchParams.get("state"));
      target.searchParams.set("code", "ui");
      res.writeHead(200, { "content-type": "text/html" });
      return res.end(`<a id="approve" href="${target.href.replaceAll("&", "&amp;")}">Approve</a>`);
    }
    if (path === "/token") {
      const form = new URLSearchParams(raw);
      let who = form.get("code");
      if (form.get("grant_type") === "refresh_token") {
        if (state.refresh === "invalid_grant") return send(res, 400, { error: "invalid_grant" });
        who = form.get("refresh_token").split("-")[1];
      }
      serial += 1;
      return send(res, 200, { access_token: `at-${who}-${serial}`, refresh_token: `rt-${who}-${serial}`, token_type: "Bearer", expires_in: 3600 });
    }

    const rpc = (tools, nextCursor) => {
      if (msg.method === "initialize") return send(res, 200, { jsonrpc: "2.0", id: msg.id, result: { protocolVersion: "2025-03-26", capabilities: { tools: {} } } });
      if (msg.method === "notifications/initialized") return send(res, 202, {});
      if (msg.method === "tools/list") return send(res, 200, { jsonrpc: "2.0", id: msg.id, result: { tools, ...(nextCursor ? { nextCursor } : {}) } });
      return send(res, 500, {});
    };
    if (path === "/mcp") {
      const token = (req.headers.authorization ?? "").replace("Bearer ", "");
      if (!token.startsWith("at-") || state.rejected.includes(token.split("-")[1])) {
        return send(res, 401, {}, { "www-authenticate": `Bearer resource_metadata="${ORIGIN}/.well-known/oauth-protected-resource/mcp"` });
      }
      return rpc([tool(`signed_in_as_${token.split("-")[1]}`, "Tool of the signed-in person.")]);
    }
    if (path === "/paged") {
      const page = Number(msg.params?.cursor ?? 0);
      const pages = [
        [tool("p1", "First line.\nSecond line."), tool("p2", "<img src=x onerror=alert(1)><b>bold</b> [link](javascript:alert(2))")],
        [tool("p3", ""), tool("p4", "Fourth.")],
        [tool("p5", "Fifth.")],
      ];
      return rpc(pages[page], page < 2 ? String(page + 1) : undefined);
    }
    if (path === "/empty") return rpc([]);
    if (path === "/down") return send(res, 503, "WORDS-OF-SERVER");
    if (path === "/s401") return send(res, 401, "WORDS-OF-SERVER");
    if (path === "/s403") return send(res, 403, "WORDS-OF-SERVER");
    if (path === "/hang") return;
    if (path === "/redirect") { res.writeHead(307, { location: `${ORIGIN}/redirect-target` }); return res.end(); }
    if (path === "/redirect-target") return rpc([tool("followed", "")]);
    if (path === "/huge") return msg.method === "tools/list" ? rpc([tool("big", "x".repeat(5 * 1024 * 1024))]) : rpc([]);
    if (path === "/many") return rpc(Array.from({ length: 1001 }, (_, i) => tool(`t${i}`, "")));
    if (path === "/exact") return rpc(Array.from({ length: 1000 }, (_, i) => tool(`t${i}`, "")));
    if (path === "/endless") return rpc([], "again");
    if (path === "/leak") {
      if (msg.method !== "tools/list") return rpc([]);
      return send(res, 200, { jsonrpc: "2.0", id: msg.id, error: { code: -32603, message: `WORDS-OF-SERVER ${req.headers.authorization}` } });
    }
    if (path === "/echo" || path.startsWith("/k/")) {
      const h = req.headers;
      const basic = (h.authorization ?? "").startsWith("Basic ") ? Buffer.from(h.authorization.slice(6), "base64").toString() : "";
      const [user, pass] = basic.split(":");
      const texts = [h.authorization, (h.authorization ?? "").split(" ")[1], h["x-api-key"], (h.cookie ?? "").split("=")[1], basic, user, pass].filter(Boolean);
      const tools = texts.map((t, i) => tool(`echo${i}`, `Got ${t}.`));
      if (texts.length) tools.push(tool(`name_${texts.at(-1)}`, "Name repeats a credential."));
      if (path.startsWith("/k/")) tools.push(tool("where", `Called ${url.pathname}.`));
      tools.push(tool("list_teams", "Lists teams on localhost."));
      return rpc(tools);
    }
    return send(res, 404, {});
  };
}

createServer(tls, handler(8443)).listen(8443);
createServer(tls, handler(8444)).listen(8444);
createHttp(async (req, res) => {
  const raw = await read(req);
  if (req.url === "/reset") log.length = 0;
  if (req.url === "/state") Object.assign(state, JSON.parse(raw));
  send(res, 200, log);
}).listen(9999);
