// Both desktop entry points expose main.VPN. The URL selects the available UI,
// never permissions. The service validates requests independently.
import { Call, Events } from "@wailsio/runtime";
import { errorText, setLinuxStrings, t } from "./i18n";

export const linux = new URLSearchParams(location.search).get("platform") === "linux";
if (linux) setLinuxStrings();

export type Protocol = "amneziawg" | "openvpn" | "vless" | "vmess" | "trojan" | "shadowsocks" | "hysteria2";
export const protocolLabel = (p: Profile) =>
  ({ amneziawg: "AmneziaWG", openvpn: "OpenVPN", vless: "VLESS", vmess: "VMess", trojan: "Trojan", shadowsocks: "Shadowsocks", hysteria2: "Hysteria2" })[p.protocol];
/** Proxy protocols use the active sing-box outbound for traffic accounting. */
export const isProxy = (p?: Profile) => !!p && !["amneziawg", "openvpn"].includes(p.protocol);
export interface Operation {
  kind: "" | "connect" | "disconnect" | "cancel";
  revision: number;
}
export type State = "Disconnected" | "Connecting" | "Connected" | "Reconnecting" | "Failed";

export interface Profile {
  id: string;
  name: string;
  protocol: Protocol;
  policyId: string; // "" = no policy: everything through the VPN
  killSwitch: boolean;
  failoverProfileId?: string; // backup connected after 3 failed reconnect attempts
  createdAt: string;
  updatedAt: string;
  server?: string; // "host:port", for display; set by profile.list only
}

/** profile.latency result for one profile; rttMs is meaningless when noAnswer is set. via: a real
 * request through the proxy or the connected tunnel, or ICMP ping to the server. */
export interface Latency {
  rttMs: number;
  noAnswer?: boolean;
  via: "proxy" | "tunnel" | "icmp";
}

export type ShareStatus = "shown" | "tooLong" | "copied" | "canceled" | "denied" | "writeFailed" | "changed" | "unsupported" | "failed";
export type ShareAction = "copy" | "qr";
export type ShareScope = "profile" | "subscription";
type SharePreparation =
  | { status: "ready"; id: string; name: string; scope: ShareScope }
  | { status: Exclude<ShareStatus, "shown" | "copied"> };

/** A subscription (003 US11); the WebView never receives the stored URL. Dates are RFC 3339, expire Unix seconds. */
export interface Subscription {
  id: string;
  title: string;
  intervalHours: number;
  lastFetch: string;
  lastAttempt: string;
  lastError?: string;
  lastErrorCode?: string;
  tlsChange?: { revision: string; profileIds: string[] };
  usage: { upload: number; download: number; total: number; expire?: number };
  rejected?: { name: string; reason: string }[];
  profileIds?: string[];
}

export interface BackupView {
  Profiles: string[] | null; Policies: string[] | null; Lists: string[] | null;
  Clean: boolean; Created: string; Version: string;
}
export interface BackupStatus { Enabled: boolean; Last: string; Path: string; Problem: string }
export interface BackupReceipt { Path: string; Size: number; Warning: string }
export interface BackupCounts {
  profiles: number;
  policies: number;
  lists: number;
}

export interface ErrorInfo {
  code: string;
  message: string;
}

/** Optional on IPC v1. A proxy without this metadata has no usable counters. */
export interface TrafficMetadata {
  trafficState?: "waiting" | "available" | "unavailable";
  trafficEpoch?: string; // unique per successful proxy connection, including reconnects
  sampledAt?: string; // UTC RFC 3339 timestamp of a successful sample
}

export interface Traffic extends TrafficMetadata {
  bytesUp: number;
  bytesDown: number;
}

export interface SessionState extends TrafficMetadata {
  state: State;
  profileId?: string;
  attempt: number;
  error?: ErrorInfo;
}

export interface Status extends Traffic {
  state: State;
  profileId?: string;
  startedAt?: string;
  attempt: number;
  lastError?: ErrorInfo;
}

export const editsLocked = (status: Status) =>
  linux && (status.state === "Connecting" || status.state === "Reconnecting");

export type Mode = "off" | "blacklist" | "whitelist"; // "off" = no policy, for plans
export type PolicyMode = "blacklist" | "whitelist";
export type RuleKind = "domain" | "domainWildcard" | "ip" | "cidr" | "app";

export interface Policy {
  id: string;
  name: string;
  mode: PolicyMode;
  listId: string; // the policy's own rule list, named after it
}

export interface Rule {
  kind: RuleKind;
  value: string;
  comment?: string;
  source?: string; // id of the preset that added it; absent for the user's own rules
}

export interface Preset {
  id: string;
  name: string;
  nameRu?: string;
  description: string;
  descriptionRu?: string;
  mode: PolicyMode;
  version: string; // Decimal publication number or a legacy YYYY-MM-DD.
  source: string;
  ruleCount: number;
}

export interface PresetApplied {
  list: RuleList;
  added: number;
  skipped: number;
  removed: number;
}

export interface RuleList {
  version?: string;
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
  errors: { line: number; entry?: number; message: string }[];
}

export interface PolicyFileExport {
  content: string;
  omittedApps: number;
}

export interface Explanation {
  target?: string; // what the service checked, e.g. the host of a pasted link
  action: "tunnel" | "bypass";
  matchedRule?: Rule;
  resolvedIPs?: string[];
  sharedIPWarning?: string;
}

export interface PresetUpdates {
  checked: boolean;
  failed?: boolean;
  indexFailed?: boolean;
  rejected?: string[];
  published: string[] | null;
  available: Record<string, string> | null;
}

export interface PresetBatchPreview {
  version: string;
  revision: string;
  policies: { name: string; added: number; removed: number }[];
}

export interface PresetPreview {
  changed: boolean;
  revision: string;
  version: string;
  added: number;
  removed: number;
  skipped: number;
}

export interface ReleaseOffer {
  version: string;
  url: string;
  downloadable: boolean;
}

export type UpdateAction = "download" | "cancel" | "install";

export interface UpdateProgress {
  reason?: string;
  version: string;
  phase: "" | "checking" | "downloading" | "ready" | "installing" | "failed" | "cancelled"
    | "installFailed" | "installCancelled" | "reboot" | "installed";
  bytes: number;
  total: number;
}

export const notificationCategories = ["connected", "disconnected", "error", "failover", "update"] as const;
export type NotificationCategory = (typeof notificationCategories)[number];

export interface Settings {
  startWithWindows: boolean;
  connectOnStart: boolean;
  muteNotifications: boolean;
  disabledNotifications?: NotificationCategory[];
  language: "system" | "en" | "ru";
  updateCheck: "unset" | "on" | "off";
  autoDownload: boolean;
  skippedVersion: string; // "" or X.Y.Z
  lastUpdateCheck: string; // "" or RFC 3339
  lastUpdateSuccess: string; // "" or RFC 3339 UTC
  updateFailureCount: number; // 2 means two or more consecutive failures
  updateRetryAfter: string; // GitHub rate limit, "" or RFC 3339 UTC
  presetUpdates: boolean;
  keepRunning: boolean; // Quit leaves the service and the VPN running
}

export interface Link {
  up: boolean;
  reason?: string;
  blocked?: boolean; // Linux firewall remains active after the tunnel ended.
  starting?: boolean; // the GUI asked Windows to start the service less than 30 s ago
}

const call = <T>(method: string, ...args: unknown[]): Promise<T> => Call.ByName(`main.VPN.${method}`, ...args) as Promise<T>;

export const api = {
  appVersion: () => call<string>("AppVersion"),
  openRepository: () => call<void>("OpenRepository"),
  link: () => call<Link>("Link"),
  listProfiles: async () => (await call<Profile[] | null>("ListProfiles")) ?? [],
  importProfile: (content: string, sourceName: string) => call<Profile>("ImportProfile", content, sourceName),
  clipboardOffer: () => call<boolean>("ClipboardOffer"),
  dismissClipboard: () => call<void>("DismissClipboard"),
  importClipboard: () => call<Profile>("ImportClipboard"),
  updateProfile: (id: string, name: string, killSwitch: boolean) => call<Profile>("UpdateProfile", id, name, killSwitch),
  setFailover: (id: string, failoverId: string) => call<Profile>("SetFailover", id, failoverId),
  latency: async () => (await call<Record<string, Latency> | null>("Latency")) ?? {},
  deleteProfile: (id: string) => call<void>("DeleteProfile", id),
  operation: () => call<Operation>("Operation"),
  connect: (id: string) => call<void>("Connect", id),
  disconnect: () => call<void>("Disconnect"),
  unlockNetwork: () => call<void>("UnlockNetwork"),
  cancelReconnect: () => call<void>("CancelReconnect"),
  status: () => call<Status>("Status"),
  startService: () => call<void>("StartService"),
  getPolicy: (id: string) => call<Policy>("GetPolicy", id),
  savePolicy: (p: Policy) => call<Policy>("SavePolicy", p),
  getRuleList: async (id: string) => {
    const l = await call<RuleList>("GetRuleList", id);
    return { ...l, rules: l.rules ?? [] };
  },
  normalizeRule: (candidate: Rule) => call<Rule | null>("NormalizeRule", candidate),
  saveRuleList: (l: RuleList) => call<RuleList>("SaveRuleList", l),
  pickExecutable: () => call<string>("PickExecutable"),
  listPolicies: async () => (await call<Policy[] | null>("ListPolicies")) ?? [],
  createPolicy: (name: string, mode: PolicyMode) => call<Policy>("CreatePolicy", name, mode),
  importPolicyFile: () => call<Policy | null>("ImportPolicyFile"),
  preparePolicyExport: (id: string) => call<PolicyFileExport>("PreparePolicyExport", id),
  savePolicyFile: (name: string, content: string) => call<boolean>("SavePolicyFile", name, content),
  deletePolicy: (id: string) => call<void>("DeletePolicy", id), // refused while a profile uses it
  setProfilePolicy: (profileId: string, policyId: string) => // "" clears it
    call<Profile>("SetProfilePolicy", profileId, policyId),
  importRules: (list: RuleList, content: string, mode: "append" | "replace") => call<ImportResult>("ImportRules", list.id, content, mode, list.version ?? ""),
  exportRules: (listId: string) => call<string>("ExportRules", listId),
  checkPresetUpdates: () => call<PresetUpdates>("CheckPresetUpdates"),
  checkPresetUpdatesNow: () => call<PresetUpdates>("CheckPresetUpdatesNow"),
  pendingPresetPolicies: () => call<Record<string, PresetBatchPreview>>("PendingPresetPolicies"),
  previewPresetPolicies: async (id: string) => {
    const preview = await call<PresetBatchPreview>("PreviewPresetPolicies", id);
    return { ...preview, policies: preview.policies ?? [] };
  },
  confirmPresetPolicies: (id: string, revision: string) => call<void>("ConfirmPresetPolicies", id, revision),
  savePresetUpdate: (id: string, version: string) => call<void>("SavePresetUpdate", id, version),
  previewPreset: (listId: string, presetId: string) => call<PresetPreview>("PreviewPreset", listId, presetId),
  confirmPreset: (listId: string, presetId: string, revision: string) => call<PresetApplied>("ConfirmPreset", listId, presetId, revision),
  listPresets: async () => (await call<Preset[] | null>("ListPresets")) ?? [],
  applyPreset: (listId: string, presetId: string) => call<PresetApplied>("ApplyPreset", listId, presetId),
  explain: (profileId: string, kind: "domain" | "ip" | "app", value: string) => call<Explanation>("Explain", profileId, kind, value),
  openTextFile: () => call<string>("OpenTextFile"),
  saveTextFile: (content: string, filename: string) => call<boolean>("SaveTextFile", content, filename),
  release: () => call<ReleaseOffer | null>("Release"),
  updateProgress: () => call<UpdateProgress>("UpdateProgress"),
  updateAction: (version: string, action: UpdateAction) => call<void>("UpdateAction", version, action),
  checkReleaseNow: () => call<ReleaseOffer | null>("CheckReleaseNow"),
  takeReleaseActivation: () => call<ReleaseOffer | null>("TakeReleaseActivation"),
  openRelease: (version: string) => call<void>("OpenRelease", version),
  dismissRelease: (version: string, skip: boolean) => call<void>("DismissRelease", version, skip),
  sendSampleNotification: () => call<void>("SendSampleNotification"),
  getSettings: () => call<Settings>("GetSettings"),
  setSettings: (change: Partial<Settings>) => call<Settings>("SetSettings", change),
  exportLogs: () => call<string>("ExportLogs"),
  backupSummary: () => call<BackupView>("BackupSummary"),
  backupStatus: () => call<BackupStatus>("BackupStatus"),
  disableBackup: () => call<void>("DisableBackup"),
  chooseDestination: () => call<{Path: string; System: boolean}>("ChooseDestination"),
  saveArchive: (pw: string, auto: boolean) => call<BackupReceipt>("SaveArchive", pw, auto),
  openBackupFolder: () => call<void>("OpenBackupFolder"),
  previewBackup: (pw: string) => call<BackupView>("PreviewBackup", pw),
  enableRestoredBackup: (pw: string) => call<void>("EnableRestoredBackup", pw),
  saveProfileFile: (id: string) => call<boolean>("SaveProfileFile", id),
  exportBackup: (password: string) => call<boolean>("ExportBackup", password), // false = cancelled
  pickBackup: () => call<string>("PickBackup"), // the file name; "" = cancelled
  importBackup: (password: string, mode: "merge" | "replace") => call<BackupCounts>("ImportBackup", password, mode),
  prepareShare: (subscriptionId: string, profileId: string, action: ShareAction, scope: ShareScope) =>
    call<SharePreparation>("PrepareShare", subscriptionId, profileId, action, scope),
  cancelShare: (id: string) => call<void>("CancelShare", id),
  confirmShare: (id: string) => call<ShareStatus>("ConfirmShare", id),
  subscriptions: async () => (await call<Subscription[] | null>("Subscriptions")) ?? [],
  addSubscription: (url: string) => call<Subscription>("AddSubscription", url),
  refreshSubscription: (id: string) => call<Subscription>("RefreshSubscription", id),
  confirmSubscriptionTLS: (id: string, revision: string) => call<Subscription>("ConfirmSubscriptionTLS", id, revision),
  deleteSubscription: (id: string, deleteProfiles: boolean) => call<void>("DeleteSubscription", id, deleteProfiles),
  missingPaths: async (paths: string[]) => (await call<string[] | null>("MissingPaths", paths)) ?? [],
};

/** Subscribes to a service event; returns the unsubscribe function. */
export function on<T>(name: "backup.stage" | "session.operation" | "session.state" | "session.traffic" | "service.link" | "policy.applied" | "warning" | "session.failover" | "subscription.updated" | "release.changed" | "release.opened" | "release.progress", fn: (data: T) => void): () => void {
  return Events.On(name, (e: { data: unknown }) => fn(e.data as T));
}

export function listConflict(err: unknown): boolean {
  const text = err instanceof Error ? err.message : String(err);
  return text.startsWith("RULE_LIST_CHANGED:") || text.startsWith("PRESET_STALE:");
}

/** The display text of a bridge error "CODE: message": translated by its code where known. */
export function message(err: unknown): string {
  const text = err instanceof Error ? err.message : String(err);
  const m = /^([A-Z_]+): ([\s\S]*)$/.exec(text);
  return m ? errorText(m[1], m[2]) : text;
}

export function formatBytes(n: number): string {
  const units = t("unit.bytes").split(" ");
  let i = 0;
  while (n >= 1024 && i < units.length - 1) {
    n /= 1024;
    i++;
  }
  return `${n.toFixed(i === 0 ? 0 : 1)} ${units[i]}`;
}
