// A throwaway MCP server and authorization server for screenshots.
import { readFileSync } from "node:fs";
import { createServer } from "node:https";

const ORIGIN = "https://localhost:8443";
const TOOLS = [
  ["search_issues", "Search issues by text, label or assignee. Returns at most 50 results per page."],
  ["get_issue", "Read one issue with its comments."],
  ["create_issue", "Create an issue in a project.\nThe title is required; the description accepts Markdown."],
  ["update_issue", "Change the title, status, labels or assignee of an issue."],
  ["list_projects", "List the projects you can see."],
  ["add_comment", "Comment on an issue."],
  ["list_labels", ""],
  ["upload_attachment", "Attach a file to an issue. Files over 25 MB are refused."],
];
const server = createServer({ key: readFileSync(process.argv[2]), cert: readFileSync(process.argv[3]) }, async (req, res) => {
  const url = new URL(req.url, ORIGIN);
  const json = (status, body, headers = {}) => {
    res.writeHead(status, { "content-type": "application/json", ...headers });
    res.end(JSON.stringify(body));
  };
  let raw = "";
  for await (const chunk of req) raw += chunk;
  console.log(req.method, url.pathname, raw.slice(0, 80));
  const rpc = () => {
    const { id, method } = JSON.parse(raw);
    if (method === "initialize") return json(200, { jsonrpc: "2.0", id, result: { protocolVersion: "2025-03-26", capabilities: { tools: {} } } });
    if (method === "notifications/initialized") return json(202, {});
    if (method === "tools/list") return json(200, { jsonrpc: "2.0", id, result: { tools: TOOLS.map(([name, description]) => ({ name, description, inputSchema: { type: "object" } })) } });
    return json(500, {});
  };
  switch (url.pathname) {
    case "/plain":
      return rpc();
    case "/down":
      return json(503, {});
    case "/mcp":
      if (req.headers.authorization === "Bearer example") return rpc();
      return json(401, {}, { "www-authenticate": `Bearer resource_metadata="${ORIGIN}/.well-known/oauth-protected-resource/mcp"` });
    case "/.well-known/oauth-protected-resource/mcp":
      return json(200, { resource: `${ORIGIN}/mcp`, authorization_servers: [ORIGIN] });
    case "/.well-known/oauth-authorization-server":
      return json(200, {
        issuer: ORIGIN,
        authorization_endpoint: `${ORIGIN}/authorize`,
        token_endpoint: `${ORIGIN}/token`,
        registration_endpoint: `${ORIGIN}/register`,
        response_types_supported: ["code"],
        code_challenge_methods_supported: ["S256"],
        token_endpoint_auth_methods_supported: ["none"],
      });
    case "/register":
      return json(201, { client_id: "shots", token_endpoint_auth_method: "none" });
    case "/authorize": {
      const target = new URL(url.searchParams.get("redirect_uri"));
      target.searchParams.set("state", url.searchParams.get("state"));
      target.searchParams.set("code", "c");
      res.writeHead(200, { "content-type": "text/html" });
      return res.end(`<a id="approve" href="${target.href.replaceAll("&", "&amp;")}">Approve</a>`);
    }
    case "/token":
      return json(200, { access_token: "example", refresh_token: "example-refresh", token_type: "Bearer", expires_in: 3600 });
  }
  json(404, {});
});
server.listen(8443);
