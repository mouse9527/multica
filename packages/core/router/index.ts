// Added by the mouse9527/multica fork: Router page settings (M-105), issue
// coverage and overlaps (M-194), and the Super Agent chat's working panel
// (M-356).
// Modified for the mouse9527/multica fork: the chat list's working indicator (M-363, M-366), a chat's pending events (M-659), the owner's to-do book (M-700), the issues its keys open (M-764), the owner's own words with a choice (M-795), and issue trees excluded from a subscription (M-802).

export * from "./types";
export {
  createRouterSubscription,
  deleteRouterSubscription,
  getRouterChatPending,
  sendRouterChatPending,
  listRouterChatScopeIssues,
  listRouterChatWorking,
  listRouterChatsScopeIssues,
  listRouterChatsWorking,
  listRouterChats,
  listRouterDispatches,
  listRouterIssueCovering,
  listRouterSubscriptionChanges,
  listRouterSubscriptions,
  RouterScopeOverlapError,
  setRouterSubscriptionPaused,
  updateRouterSubscription,
} from "./api";
export {
  groupRouters,
  isSubscriptionPaused,
  latestDispatch,
  reconciledThrough,
  routerStatus,
  routerSubscriptionsOfChat,
  unboundSubscriptions,
} from "./group";
export {
  ROUTER_POLL_MS,
  routerChangesOptions,
  routerChatPendingOptions,
  routerChatScopeIssuesOptions,
  routerChatWorkingOptions,
  routerChatsScopeIssuesOptions,
  routerChatsWorkingOptions,
  routerChatsOptions,
  routerIssueCoveringOptions,
  routerKeys,
  routerLastDispatchOptions,
  routerSubscriptionsOptions,
  useLastRouterDispatch,
} from "./queries";
export {
  addRouterScopes,
  findScopeSubscription,
  RouterScopeTakenError,
  releaseRouter,
  routerSettingsDiff,
  setRouterPaused,
  updateRouterSettings,
  useAddRouterScopes,
  useReleaseRouter,
  useRemoveRouterScope,
  useSetRouterPaused,
  useUpdateRouterSettings,
} from "./mutations";
export {
  applyRouterChatsWorkingAction,
  applyRouterWorkingAction,
  ROUTER_WORKING_COALESCE_MS,
  ROUTER_WORKING_EVENTS,
  routerWorkingAction,
  useRouterChatWorking,
  useRouterChatWorkingInList,
  useRouterChatsWorking,
  useRouterChatsWorkingRead,
} from "./working";
export {
  emptyRouterChatPending,
  isRouterPendingFor,
  ROUTER_PENDING_RECHECK_MS,
  routerPendingRecheckDelay,
  routerPendingSecondsLeft,
  useRouterChatPending,
  useSendRouterChatPending,
} from "./pending";
export {
  decideOwnerTodo,
  EMPTY_OWNER_TODO_BOOK,
  getOwnerTodoBook,
  isChatStatusChangeFor,
  isOwnerTodoFor,
  OWNER_TODO_FLAG,
  OWNER_TODO_NOTE_MAX,
  OWNER_TODO_OTHER_KEY,
  OwnerTodoBookSchema,
  ownerTodoBookOptions,
  ownerTodoKey,
  refreshOwnerTodoBook,
  ownerTodoUndoDeadline,
  recommendedOptionKey,
  splitOwnerTodos,
  stampOwnerTodoUndo,
  undoOwnerTodo,
  useDecideOwnerTodo,
  useOwnerTodoBook,
  useReadOwnerTodoBooks,
  useUndoOwnerTodo,
} from "./owner-todo";
export type { OwnerTodo, OwnerTodoBook, OwnerTodoDecideInput, OwnerTodoDecision, OwnerTodoOption } from "./owner-todo";
export {
  compareOwnerTodosByWriting,
  OwnerTodoDraftTracker,
  ownerTodoNumbers,
  ownerTodoPlaces,
  ownerTodoReportOf,
  ownerTodoViewOf,
  postOwnerTodoView,
  reportOwnerTodoView,
  useOwnerTodoSend,
} from "./owner-todo-view";
export type { OwnerTodoReport, OwnerTodoReportCard, OwnerTodoSend, OwnerTodoViewCard } from "./owner-todo-view";
export {
  getOwnerTodoIssueRef,
  ownerTodoIssueRefOptions,
  ownerTodoIssueWorkspaces,
  pickOwnerTodoIssueRef,
  useOwnerTodoIssueRef,
} from "./owner-todo-issue-ref";
export type { OwnerTodoIssueRef } from "./owner-todo-issue-ref";
export { OWNER_TODO_DECISION_PREFIX, parseOwnerTodoDecisionMessage, parseOwnerTodoDecisionsMessage } from "./owner-todo-message";
export type { OwnerTodoDecisionMessage } from "./owner-todo-message";
export type { RouterWorkingAction, RouterWorkingContext, RouterWorkingEvent } from "./working";
export type { AddRouterScopesInput, AddRouterScopesResult, RouterReleaseMode } from "./mutations";
export {
  excludeRouterIssue,
  listRouterExclusions,
  removeRouterExclusion,
  RouterExcludeNotInScopeError,
  RouterExclusionSchema,
  routerExclusionsOptions,
  useExcludeRouterIssue,
  useRemoveRouterExclusion,
} from "./exclusions";
export type { RouterExclusion } from "./exclusions";

/** Frontend flag: on only while router_v1, router_dispatch and router_chat all are. */
export const ROUTER_CHAT_FLAG = "router_chat";

/** Frontend flag: the Super Agent chat's working panel; on only while router_chat is. */
export const ROUTER_CHAT_WORKING_FLAG = "router_chat_working";
