// Fork of mouse9527/multica: OIDC login (M-881).
export { oidcExchange, oidcStartUrl, OIDC_CALLBACK_PATH, OIDC_START_PATH } from "./api";
export {
  oidcAuthConfigStore,
  useOIDCLoginConfig,
  OIDC_DEFAULT_LABEL,
} from "./config";
export type { OIDCLoginConfig } from "./config";
