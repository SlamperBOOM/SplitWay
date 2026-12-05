// Typed wrapper over the Go bridge (cmd/vpnui/service.go). Every call is a typed request the
// privileged service validates; the GUI never touches secrets beyond sending import content.
import { Call, Events } from "@wailsio/runtime";

export type Protocol = "amneziawg" | "openvpn";
export type State = "Disconnected" | "Connecting" | "Connected" | "Reconnecting" | "Failed";

export interface Profile {
  id: string;
  name: string;
  protocol: Protocol;
  policyId: string;
  killSwitch: boolean;
  createdAt: string;
  updatedAt: string;
  server?: string; // "host:port", for display; set by profile.list only
}

export interface ErrorInfo {
  code: string;
  message: string;
}

export interface Status {
  state: State;
  profileId?: string;
  startedAt?: string;
  bytesUp: number;
  bytesDown: number;
  attempt: number;
  lastError?: ErrorInfo;
}

export type Mode = "off" | "blacklist" | "whitelist";
export type RuleKind = "domain" | "domainWildcard" | "ip" | "cidr" | "app";

export interface Policy {
  id: string;
  name: string;
  mode: Mode;
  blacklistListId: string;
  whitelistListId: string;
  allowLocalNetwork: boolean;
}

export interface Rule {
  kind: RuleKind;
  value: string;
  comment?: string;
}

export interface RuleList {
  id: string;
  name: string;
  rules: Rule[];
}

export interface Applied {
  profileId: string;
  ruleCount: number;
  durationMs: number;
}

export interface ImportResult {
  added: number;
  skipped: number;
  errors: { line: number; message: string }[];
}

export interface Explanation {
  action: "tunnel" | "bypass";
  matchedRule?: Rule;
  resolvedIPs?: string[];
  sharedIPWarning?: string;
}

export interface Settings {
  startWithWindows: boolean;
  connectOnStart: boolean;
}

export interface Link {
  up: boolean;
  reason?: string;
}

const call = <T>(method: string, ...args: unknown[]): Promise<T> => Call.ByName(`main.VPN.${method}`, ...args) as Promise<T>;

export const api = {
  link: () => call<Link>("Link"),
  listProfiles: async () => (await call<Profile[] | null>("ListProfiles")) ?? [],
  importProfile: (content: string, sourceName: string) => call<Profile>("ImportProfile", content, sourceName),
  updateProfile: (id: string, name: string, killSwitch: boolean) => call<Profile>("UpdateProfile", id, name, killSwitch),
  deleteProfile: (id: string) => call<void>("DeleteProfile", id),
  connect: (id: string) => call<void>("Connect", id),
  disconnect: () => call<void>("Disconnect"),
  cancelReconnect: () => call<void>("CancelReconnect"),
  status: () => call<Status>("Status"),
  startService: () => call<void>("StartService"),
  getPolicy: (id: string) => call<Policy>("GetPolicy", id),
  savePolicy: (p: Policy) => call<Policy>("SavePolicy", p),
  getRuleList: async (id: string) => {
    const l = await call<RuleList>("GetRuleList", id);
    return { ...l, rules: l.rules ?? [] };
  },
  saveRuleList: (l: RuleList) => call<RuleList>("SaveRuleList", l),
  pickExecutable: () => call<string>("PickExecutable"),
  listPolicies: async () => (await call<Policy[] | null>("ListPolicies")) ?? [],
  createPolicy: (name: string, shareFrom: string) => call<Policy>("CreatePolicy", name, shareFrom),
  setProfilePolicy: (profileId: string, policyId: string) => call<Profile>("SetProfilePolicy", profileId, policyId),
  importRules: (listId: string, content: string, mode: "append" | "replace") => call<ImportResult>("ImportRules", listId, content, mode),
  exportRules: (listId: string) => call<string>("ExportRules", listId),
  explain: (profileId: string, kind: "domain" | "ip" | "app", value: string) => call<Explanation>("Explain", profileId, kind, value),
  openTextFile: () => call<string>("OpenTextFile"),
  saveTextFile: (content: string, filename: string) => call<boolean>("SaveTextFile", content, filename),
  getSettings: () => call<Settings>("GetSettings"),
  setSettings: (change: Partial<Settings>) => call<Settings>("SetSettings", change),
  exportLogs: () => call<string>("ExportLogs"),
  missingPaths: async (paths: string[]) => (await call<string[] | null>("MissingPaths", paths)) ?? [],
};

/** Subscribes to a service event; returns the unsubscribe function. */
export function on<T>(name: "session.state" | "session.traffic" | "service.link" | "policy.applied" | "warning", fn: (data: T) => void): () => void {
  return Events.On(name, (e: { data: unknown }) => fn(e.data as T));
}

/** Strips the "CODE: " prefix the bridge errors carry, for display. */
export function message(err: unknown): string {
  const text = err instanceof Error ? err.message : String(err);
  return text.replace(/^[A-Z_]+: /, "");
}

export function formatBytes(n: number): string {
  const units = ["B", "KB", "MB", "GB", "TB"];
  let i = 0;
  while (n >= 1024 && i < units.length - 1) {
    n /= 1024;
    i++;
  }
  return `${n.toFixed(i === 0 ? 0 : 1)} ${units[i]}`;
}
