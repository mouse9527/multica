import type { LocaleResources } from "@multica/core/i18n";
import jaDocs from "./ja/docs.json";
import jaCommon from "./ja/common.json";
import jaAuth from "./ja/auth.json";
import jaSettings from "./ja/settings.json";
import jaIssues from "./ja/issues.json";
import jaAgents from "./ja/agents.json";
import jaEditor from "./ja/editor.json";
import jaOnboarding from "./ja/onboarding.json";
import jaInvite from "./ja/invite.json";
import jaLabels from "./ja/labels.json";
import jaMembers from "./ja/members.json";
import jaMyIssues from "./ja/my-issues.json";
import jaSearch from "./ja/search.json";
import jaInbox from "./ja/inbox.json";
import jaWorkspace from "./ja/workspace.json";
import jaProjects from "./ja/projects.json";
import jaAutopilots from "./ja/autopilots.json";
import jaSkills from "./ja/skills.json";
import jaChat from "./ja/chat.json";
import jaModals from "./ja/modals.json";
import jaRuntimes from "./ja/runtimes.json";
import jaLayout from "./ja/layout.json";
import jaUsage from "./ja/usage.json";
import jaUi from "./ja/ui.json";
import jaSquads from "./ja/squads.json";
import jaBilling from "./ja/billing.json";
// Modified by the mouse9527/multica fork (M-105): the Router namespace.
import jaRouter from "./ja/router.json";
// Modified by the mouse9527/multica fork (M-43): the password login namespace.
import jaPasswordauth from "./ja/passwordauth.json";
// Modified by the mouse9527/multica fork (M-881): the OIDC login namespace.
import jaOidcauth from "./ja/oidcauth.json";
import jaEvolution from "./ja/evolution.json";
// mouse9527/multica fork (M-230): the OAuth MCP namespace.
import jaMcpOAuth from "./ja/mcpoauth.json";

const resources: LocaleResources = {
  docs: jaDocs,
  common: jaCommon,
  auth: jaAuth,
  settings: jaSettings,
  issues: jaIssues,
  agents: jaAgents,
  editor: jaEditor,
  onboarding: jaOnboarding,
  invite: jaInvite,
  labels: jaLabels,
  members: jaMembers,
  "my-issues": jaMyIssues,
  search: jaSearch,
  inbox: jaInbox,
  workspace: jaWorkspace,
  projects: jaProjects,
  autopilots: jaAutopilots,
  skills: jaSkills,
  chat: jaChat,
  modals: jaModals,
  runtimes: jaRuntimes,
  layout: jaLayout,
  usage: jaUsage,
  ui: jaUi,
  squads: jaSquads,
  billing: jaBilling,
  router: jaRouter,
  passwordauth: jaPasswordauth,
  oidcauth: jaOidcauth,
  evolution: jaEvolution,
  mcpoauth: jaMcpOAuth,
};

export default resources;
