import type { LocaleResources } from "@multica/core/i18n";
import frDocs from "./fr/docs.json";
import frCommon from "./fr/common.json";
import frAuth from "./fr/auth.json";
import frSettings from "./fr/settings.json";
import frIssues from "./fr/issues.json";
import frAgents from "./fr/agents.json";
import frEditor from "./fr/editor.json";
import frOnboarding from "./fr/onboarding.json";
import frInvite from "./fr/invite.json";
import frLabels from "./fr/labels.json";
import frMembers from "./fr/members.json";
import frMyIssues from "./fr/my-issues.json";
import frSearch from "./fr/search.json";
import frInbox from "./fr/inbox.json";
import frWorkspace from "./fr/workspace.json";
import frProjects from "./fr/projects.json";
import frAutopilots from "./fr/autopilots.json";
import frSkills from "./fr/skills.json";
import frChat from "./fr/chat.json";
import frModals from "./fr/modals.json";
import frRuntimes from "./fr/runtimes.json";
import frLayout from "./fr/layout.json";
import frUsage from "./fr/usage.json";
import frUi from "./fr/ui.json";
import frSquads from "./fr/squads.json";
import frBilling from "./fr/billing.json";
// Modified by the mouse9527/multica fork (M-105): the Router namespace.
import frRouter from "./fr/router.json";
// Modified by the mouse9527/multica fork (M-43): the password login namespace.
import frPasswordauth from "./fr/passwordauth.json";
// Modified by the mouse9527/multica fork (M-881): the OIDC login namespace.
import frOidcauth from "./fr/oidcauth.json";
import frEvolution from "./fr/evolution.json";
// mouse9527/multica fork (M-230): the OAuth MCP namespace.
import frMcpOAuth from "./fr/mcpoauth.json";

const resources: LocaleResources = {
  docs: frDocs,
  common: frCommon,
  auth: frAuth,
  settings: frSettings,
  issues: frIssues,
  agents: frAgents,
  editor: frEditor,
  onboarding: frOnboarding,
  invite: frInvite,
  labels: frLabels,
  members: frMembers,
  "my-issues": frMyIssues,
  search: frSearch,
  inbox: frInbox,
  workspace: frWorkspace,
  projects: frProjects,
  autopilots: frAutopilots,
  skills: frSkills,
  chat: frChat,
  modals: frModals,
  runtimes: frRuntimes,
  layout: frLayout,
  usage: frUsage,
  ui: frUi,
  squads: frSquads,
  billing: frBilling,
  router: frRouter,
  passwordauth: frPasswordauth,
  oidcauth: frOidcauth,
  evolution: frEvolution,
  mcpoauth: frMcpOAuth,
};

export default resources;
