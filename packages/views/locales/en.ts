import type { LocaleResources } from "@multica/core/i18n";
import enDocs from "./en/docs.json";
import enCommon from "./en/common.json";
import enAuth from "./en/auth.json";
import enSettings from "./en/settings.json";
import enIssues from "./en/issues.json";
import enAgents from "./en/agents.json";
import enEditor from "./en/editor.json";
import enOnboarding from "./en/onboarding.json";
import enInvite from "./en/invite.json";
import enLabels from "./en/labels.json";
import enMembers from "./en/members.json";
import enMyIssues from "./en/my-issues.json";
import enSearch from "./en/search.json";
import enInbox from "./en/inbox.json";
import enWorkspace from "./en/workspace.json";
import enProjects from "./en/projects.json";
import enAutopilots from "./en/autopilots.json";
import enSkills from "./en/skills.json";
import enChat from "./en/chat.json";
import enModals from "./en/modals.json";
import enRuntimes from "./en/runtimes.json";
import enLayout from "./en/layout.json";
import enUsage from "./en/usage.json";
import enUi from "./en/ui.json";
import enSquads from "./en/squads.json";
import enBilling from "./en/billing.json";
// Modified by the mouse9527/multica fork (M-105): the Router namespace.
import enRouter from "./en/router.json";
// Modified by the mouse9527/multica fork (M-43): the password login namespace.
import enPasswordauth from "./en/passwordauth.json";
// Modified by the mouse9527/multica fork (M-881): the OIDC login namespace.
import enOidcauth from "./en/oidcauth.json";
import enEvolution from "./en/evolution.json";
// mouse9527/multica fork (M-230): the OAuth MCP namespace.
import enMcpOAuth from "./en/mcpoauth.json";

const resources: LocaleResources = {
  docs: enDocs,
  common: enCommon,
  auth: enAuth,
  settings: enSettings,
  issues: enIssues,
  agents: enAgents,
  editor: enEditor,
  onboarding: enOnboarding,
  invite: enInvite,
  labels: enLabels,
  members: enMembers,
  "my-issues": enMyIssues,
  search: enSearch,
  inbox: enInbox,
  workspace: enWorkspace,
  projects: enProjects,
  autopilots: enAutopilots,
  skills: enSkills,
  chat: enChat,
  modals: enModals,
  runtimes: enRuntimes,
  layout: enLayout,
  usage: enUsage,
  ui: enUi,
  squads: enSquads,
  billing: enBilling,
  router: enRouter,
  passwordauth: enPasswordauth,
  oidcauth: enOidcauth,
  evolution: enEvolution,
  mcpoauth: enMcpOAuth,
};

export default resources;
