// Stand-in for @wailsio/runtime under `vite --mode mock` (vite.config.ts), so the GUI can be
// designed and checked in a browser without the Go bridge and the service. Never in a build.
// The URL picks the scene: ?state=Connected|Disconnected|Connecting|Reconnecting|Failed
// &mode=blacklist|whitelist (the first policy's type) &pol=0 (no policies) &ks=0 (kill switch off) &link=down|starting &profiles=0 &long=1
// &tab=profiles|rules|settings &rules=0 (empty lists) &many=1 (1200 rules) &lang=ru|en
// &updates=1|withdrawn|error|file-error|current for release and preset checks.
// &presetAuto=0 disables the automatic preset check while keeping manual checks available.
// &updates=1&package=1 enables the download flow. Use package=fail to simulate a failed download.
// &package=retry fails the first completed download. &slow=1 gives time to cancel.
// &install=cancel|fail|reboot changes the first installation result only.
// &autoDownload=1 opts in to background downloads. Use package=ready for an already verified update.
// &releaseToast=1 opens the release dialog as after a Windows notification click.
// &do=step;step… after load, for screenshots: click:<button name>, fill:<field name>=<text>,
// focus:<field name>, scroll:<px>|end. A name is an aria-label, placeholder or text, matched by prefix.
import type { ImportResult, Subscription, UpdateAction, UpdateProgress } from "../api";
const q = new URLSearchParams(location.search);
let state = q.get("state") ?? "Connected";
const long = q.get("long") === "1";
let appendedPolicyNumber = 10;

function createMockPolicy(name: string, mode: string, entries: (typeof lists)[string]["rules"] = []) {
  const n = appendedPolicyNumber++;
  const policy = { id: `pol${n}`, name, mode, listId: `l${n}` };
  lists[policy.listId] = { id: policy.listId, name, rules: entries };
  policies = [...policies, policy];
  return policy;
}

const profiles =
  q.get("profiles") === "0"
    ? []
    : [
        {
          id: "p1",
          name: long ? "Дом — Амстердам, резервный сервер провайдера" : "Home — Amsterdam",
          protocol: "amneziawg",
          policyId: "pol1",
          killSwitch: q.get("ks") !== "0",
          createdAt: "",
          updatedAt: "",
          server: long ? "ams-backup-02.vpn.example.com:51820" : "vpn.example.com:51820",
        },
        {
          id: "p2",
          name: "Office — Frankfurt",
          protocol: "openvpn",
          policyId: "pol2",
          killSwitch: true,
          createdAt: "",
          updatedAt: "",
          server: "198.51.100.24:1194",
        },
        {
          id: "p3",
          name: "Provider NL — Amsterdam",
          protocol: "vless",
          policyId: "pol1",
          killSwitch: false,
          createdAt: "",
          updatedAt: "",
          server: "203.0.113.40:443",
        },
        {
          id: "p4",
          name: "Travel — Helsinki",
          protocol: "shadowsocks",
          policyId: "", // no policy: everything through the VPN
          killSwitch: true,
          createdAt: "",
          updatedAt: "",
          server: "192.0.2.15:8388",
        },
      ];

let subs: Subscription[] =
  q.get("subs") === "0"
    ? []
    : [
        {
          id: "s1",
          title: "Provider NL",
          intervalHours: 12,
          lastFetch: new Date(Date.now() - 3600e3).toISOString(),
          lastAttempt: new Date(Date.now() - 3600e3).toISOString(),
          usage: { upload: 2.1e9, download: 31.4e9, total: 200e9, expire: Date.now() / 1000 + 20 * 86400 },
          rejected: [{ name: "Tokyo", reason: "tuic: protocol not supported in this version" }],
          profileIds: ["p3"],
        },
        {
          id: "s2",
          title: "sub.example.org",
          intervalHours: 24,
          lastFetch: "0001-01-01T00:00:00Z",
          lastAttempt: new Date().toISOString(),
          lastError: "the server answered HTTP 502",
          usage: { upload: 0, download: 0, total: 0 },
          profileIds: [],
        },
      ];

// ?subError=legacy|stale|403|tls|expired simulates a failed background update.
const scene = q.get("subError");
const failed = subs[1];
if (scene && failed) {
  failed.lastError = "the subscription holds no share links";
  if (scene === "stale") failed.usage.expire = 1700000000;
  if (scene === "403") failed.lastError = "the server answered HTTP 403";
  if (scene === "expired") failed.lastErrorCode = "SUBSCRIPTION_EXPIRED";
  if (scene === "tls") failed.tlsChange = { revision: "mock", profileIds: ["p3"] };
}

function retrySubscription(id: string) {
  subs = subs.map(sub => sub.id === id
    ? { ...sub, lastError: undefined, lastErrorCode: undefined, tlsChange: undefined, lastFetch: new Date().toISOString() }
    : sub);
  emit("subscription.updated", { id });
  return subs.find(sub => sub.id === id);
}

type MockPolicy = { id: string; name: string; mode: string; listId: string };
let policies: MockPolicy[] =
  q.get("pol") === "0"
    ? []
    : [
        { id: "pol1", name: long ? "Банки, госуслуги и маркетплейсы" : "Banks and government", mode: q.get("mode") ?? "blacklist", listId: "l1" },
        { id: "pol2", name: "Work", mode: "whitelist", listId: "l3" },
        { id: "pol3", name: "Streaming", mode: "whitelist", listId: "l2" },
      ];
if (q.get("pol") === "0") for (const p of profiles) p.policyId = "";
const policyOf = (profileId: string) => policies.find((p) => p.id === profiles.find((x) => x.id === profileId)?.policyId);
const lists: Record<
  string,
  {
    id: string;
    name: string;
    rules: { kind: string; value: string; comment?: string; source?: string }[];
  }
> = {
  l1: {
    id: "l1",
    name: long ? "Банки, госуслуги и маркетплейсы" : "Banks and government",
    rules: [
      {
        kind: "domainWildcard",
        value: "*.gosuslugi.ru",
        comment: long ? "Госуслуги не открываются из-за рубежа" : "Government services",
      },
      { kind: "domain", value: "sberbank.ru", comment: "Bank" },
      { kind: "cidr", value: "203.0.113.0/24" },
      {
        kind: "app",
        value: "C:\\Program Files\\Bank Client\\client.exe",
        comment: "Old bank client",
      },
      {
        kind: "app",
        value: "C:\\Users\\me\\AppData\\Local\\Telegram Desktop\\Telegram.exe",
      },
      ...Array.from({ length: q.get("many") === "1" ? 1200 : 123 }, (_, i) => ({
        kind: "domainWildcard",
        value: `*.site${i}.ru`,
      })),
    ],
  },
  l2: {
    id: "l2",
    name: "Streaming",
    rules: ["youtube.com", "googlevideo.com", "ytimg.com", "netflix.com", "nflxvideo.net", "twitch.tv", "ttvnw.net", "spotify.com", "scdn.co", "hulu.com", "disneyplus.com", "bamgrid.com", "primevideo.com", "aiv-cdn.net"].map((d) => ({ kind: "domainWildcard", value: `*.${d}` })),
  },
  l3: {
    id: "l3",
    name: "Work",
    rules: [
      {
        kind: "domainWildcard",
        value: "*.corp.example.com",
        comment: "Intranet",
      },
      { kind: "cidr", value: "198.51.100.0/24" },
    ],
  },
};

if (q.get("rules") === "0") for (const l of Object.values(lists)) l.rules = [];

const direct = ["gosuslugi.ru", "sberbank.ru", "ozon.ru"];

const presets = [
  {
    id: "ru-direct",
    name: "Russian services direct",
    nameRu: "Российские сервисы напрямую",
    description: "Banks, government and shops that refuse foreign addresses.",
    descriptionRu: "Банки, госуслуги и магазины, которые не пускают с зарубежных адресов.",
    mode: "blacklist",
    version: "2026-12-06",
    source: "curated",
    ruleCount: 3,
  },
  {
    id: "blocked-in-ru",
    name: "Sites blocked in Russia",
    nameRu: "Сайты, заблокированные в России",
    description: "Sites to send through the VPN.",
    mode: "whitelist",
    version: "2026-12-06",
    source: "curated",
    ruleCount: 3,
  },
];
const presetRules = direct;
const updates = q.get("updates");
const demoRelease = { downloadable: q.has("package"), version: "2.0.0", url: "https://github.com/SlamperBOOM/SplitWay/releases/tag/v2.0.0" };
let update: UpdateProgress = { version: demoRelease.version, phase: "", bytes: 0, total: 100 };
let downloadTimer: number | undefined;
let failNextDownload = q.get("package") === "retry";
let installResult = q.get("install");
let installed = false;
const slowDownload = q.get("slow") === "1";
function showUpdate(phase: UpdateProgress["phase"], bytes = 0) {
  update = { ...update, phase, bytes };
  emit("release.progress", update);
}
let background = false;

function startDownload(automatic: boolean) {
  if (update.phase === "checking" || update.phase === "downloading" || update.phase === "installing") {
    throw new Error("Update already in progress");
  }
  background = automatic;
  showUpdate("checking");
  downloadTimer = window.setInterval(() => {
    if (update.bytes < 100) return showUpdate("downloading", update.bytes + (slowDownload ? 5 : 10));
    clearInterval(downloadTimer);
    background = false;
    const failed = failNextDownload || q.get("package") === "fail";
    failNextDownload = false;
    showUpdate(failed ? "failed" : "ready", 100);
  }, slowDownload ? 400 : 300);
}

function finishInstall() {
  const result = installResult;
  installResult = null;
  if (result === "cancel") return showUpdate("installCancelled");
  if (result === "fail") return showUpdate("installFailed");
  if (result === "reboot") return showUpdate("reboot");
  installed = true;
  releaseVisible = false;
  settings.skippedVersion = "";
  state = "Disconnected";
  emit("session.state", { state });
  showUpdate("installed", 100);
  emit("release.changed", null);
}

function cancelDownload() {
  if (update.phase !== "checking" && update.phase !== "downloading") return;
  clearInterval(downloadTimer);
  background = false;
  showUpdate("cancelled");
}

function syncDownload() {
  if (settings.updateCheck !== "on" || !settings.autoDownload || !releaseVisible || settings.skippedVersion === demoRelease.version) {
    if (background) cancelDownload();
    return;
  }
  if (demoRelease.downloadable && !update.phase) startDownload(true);
}

let activatedRelease = q.get("releaseToast") === "1" ? demoRelease : null;
const updatedPreset = presets[0];
if (updates) {
  updatedPreset.version = "1";
  for (const id of ["l1", "l3"]) lists[id].rules.push({ kind: "domain", value: "old.example", source: updatedPreset.id });
}
let releaseVisible = !!updates && updates !== "error" && updates !== "file-error" && updates !== "current";
const previewPreset = (listId: string, presetId: string) => {
  const list = lists[listId];
  const changed = updatedPreset.version === "2" && presetId === updatedPreset.id &&
    list.rules.some((r) => r.source === presetId && r.value === "old.example");
  return { changed, added: changed ? 1 : 0, removed: changed ? 1 : 0, skipped: 0,
    version: updatedPreset.version, revision: JSON.stringify([list, updatedPreset.version]) };
};

const previewPolicies = (presetId: string) => {
  const revisions = Object.values(lists).map((list) => ({ list, preview: previewPreset(list.id, presetId) }));
  return {
    version: updatedPreset.version,
    revision: JSON.stringify(revisions.map(({ preview }) => preview.revision)),
    policies: revisions.filter(({ preview }) => preview.changed).map(({ list, preview }) => ({
      name: list.name, added: preview.added, removed: preview.removed,
    })),
  };
};

let manuallyChecked = false;
function catalogResult() {
  const checked = settings.presetUpdates || manuallyChecked;
  const failed = checked && updates === "error";
  return {
    checked: checked && !failed,
    failed: failed || (checked && updates === "file-error"), indexFailed: failed,
    rejected: checked && updates === "file-error" ? [updatedPreset.id] : [],
    published: checked && !failed ? presets.filter((p) => p !== updatedPreset || updates !== "withdrawn").map((p) => p.id) : null,
    available: checked && updates === "1" && updatedPreset.version === "1" ? { [updatedPreset.id]: "2" } : {},
  };
}

// ?delay=1500&commandError=1 exercises a slow command and a retryable failure.
let operation = { kind: "", revision: 0 };
let currentProfile = "p1";
function publish(kind: string) {
  operation = { kind, revision: operation.revision + 1 };
  emit("session.operation", operation);
}
async function command(kind: string, profile?: string) {
  publish(kind);
  const revision = operation.revision;
  if (profile) {
    currentProfile = profile;
    state = "Connecting";
    emit("session.state", { state, profileId: profile });
  }
  await new Promise(resolve => setTimeout(resolve, Number(q.get("delay") ?? 1200)));
  if (revision !== operation.revision) return;
  const failed = q.get("commandError") === "1";
  if (!failed || profile) {
    state = failed ? "Failed" : profile ? "Connected" : "Disconnected";
    emit("session.state", { state, profileId: profile });
  }
  publish("");
  if (failed) throw new Error("Command failed");
}

const handlers: Record<string, (...a: any[]) => unknown> = {
  AppVersion: () => installed ? demoRelease.version : "1.0.0-dev",
  OpenRepository: () => emit("mock.repository", null),
  Link: () =>
    q.get("link") === "down"
      ? { up: false, reason: "SERVICE_NOT_RUNNING" }
      : q.get("link") === "starting"
        ? { up: false, reason: "SERVICE_NOT_RUNNING", starting: true }
        : { up: true },
  StartService: () => setTimeout(() => emit("service.link", { up: false, reason: "SERVICE_NOT_RUNNING", starting: true }), 5),
  ListProfiles: () => profiles,
  Operation: () => operation,
  Connect: (id: string) => command("connect", id),
  Disconnect: () => command(state === "Connecting" ? "cancel" : "disconnect"),
  CancelReconnect: () => command("cancel"),
  Status: () => ({
    state,
    profileId: state === "Disconnected" ? undefined : currentProfile,
    startedAt: state === "Connected" ? new Date(Date.now() - 8047_000).toISOString() : undefined,
    bytesUp: 222_298_112,
    bytesDown: 1_503_238_553,
    attempt: state === "Reconnecting" ? 3 : 0,
    lastError:
      state === "Reconnecting" || state === "Failed"
        ? {
            code: "HANDSHAKE_TIMEOUT",
            message: "The server did not answer the handshake within 15 s.",
          }
        : undefined,
  }),
  GetPolicy: (id: string) => policies.find((p) => p.id === id) ?? Promise.reject(new Error("NOT_FOUND: no such policy")),
  ListPolicies: () => policies,
  GetRuleList: (id: string) => lists[id],
  SavePolicy: (p: MockPolicy) => {
    const old = policies.find((x) => x.id === p.id)!;
    lists[old.listId].name = p.name; // the list follows its policy's name
    policies = policies.map((x) => (x.id === p.id ? { ...p, listId: old.listId } : x));
    return policies.find((x) => x.id === p.id);
  },
  CreatePolicy: createMockPolicy,
  ImportPolicyFile: () => createMockPolicy("Shared policy", "whitelist", [
    { kind: "domain", value: "shared.example", comment: "Imported rule" },
  ]),
  PreparePolicyExport: (id: string) => {
    const policy = policies.find((p) => p.id === id);
    if (!policy) throw new Error("Policy not found");
    const list = lists[policy.listId];
    const rules = list.rules.filter((rule) => rule.kind !== "app");
    return {
      content: JSON.stringify({ format: "splitway-policy", version: 1, name: policy.name, mode: policy.mode, rules }),
      omittedApps: list.rules.length - rules.length,
    };
  },
  SavePolicyFile: () => true,
  DeletePolicy: (id: string) => {
    const users = profiles.filter((p) => p.policyId === id).map((p) => p.name);
    if (users.length) return Promise.reject(new Error(`BAD_REQUEST: the policy is used by: ${users.join(", ")}`));
    policies = policies.filter((p) => p.id !== id);
  },
  SetProfilePolicy: (id: string, policyId: string) => Object.assign(profiles.find((p) => p.id === id)!, { policyId }),
  ImportProfile: (content: string) =>
    content.includes("bad")
      ? Promise.reject(new Error("PROFILE_INVALID: line 3: unknown key \"Endpointt\""))
      : (profiles.push({ ...profiles[0], id: `p${profiles.length + 1}`, name: "Imported — Warsaw", policyId: "", server: "198.51.100.77:51820" }), profiles.at(-1)),
  NormalizeRule: (r: { kind: string; value: string }) => {
    const value = r.value.toLowerCase().replace(/\.$/, "");
    return !value || /\s/.test(value) ? null : { ...r, value };
  },
  SaveRuleList: (l: (typeof lists)[string]) => {
    setTimeout(() => emit("policy.applied", { durationMs: 38, ruleCount: l.rules.length }), 50);
    return (lists[l.id] = l);
  },
  MissingPaths: (paths: string[]) => paths.filter((x) => x.includes("Bank Client")),
  UpdateProfile: (id: string, name: string, killSwitch: boolean) =>
    Object.assign(
      profiles.find((p) => p.id === id)!,
      { name, killSwitch },
    ),
  SetFailover: (id: string, failoverProfileId: string) => Object.assign(profiles.find((p) => p.id === id)!, { failoverProfileId }),
  Latency: () => new Promise((ok) => setTimeout(() => ok({ p1: { rttMs: 42, via: "icmp" }, p2: { rttMs: 118, via: "tunnel" }, p3: { rttMs: 0, noAnswer: true, via: "proxy" } }), 600)),
  Subscriptions: () => subs,
  PrepareShare: (subscriptionId: string, profileId: string, action: string, scope: string) => {
    if ((scope !== "profile" && scope !== "subscription") || (scope === "profile") !== !!profileId ||
        (action !== "qr" && action !== "copy")) return { status: "failed" };
    const sub = subs.find((s) => s.id === subscriptionId);
    if (!sub || (profileId && !sub.profileIds?.includes(profileId))) return { status: "changed" };
    const name = profileId ? profiles.find((p) => p.id === profileId)?.name : sub.title;
    return name ? { status: "ready", name, scope, id: "mock-review" } : { status: "changed" };
  },
  CancelShare: () => null,
  ConfirmShare: () => "canceled",
  AddSubscription: (url: string) =>
    new Promise((ok, fail) =>
      setTimeout(
        () =>
          url.includes("fail")
            ? fail(new Error(scene === "expired" ? "SUBSCRIPTION_EXPIRED: expired" : "SUBSCRIPTION_FETCH_FAILED: the server answered HTTP 403"))
            : ok((subs = [...subs, { ...subs[0], id: `s${subs.length + 1}`, title: "New provider", rejected: [] }]).at(-1)),
        700,
      ),
    ),
  RefreshSubscription: (id: string) => new Promise((ok) => setTimeout(() => ok(retrySubscription(id)), 700)),
  ConfirmSubscriptionTLS: retrySubscription,
  DeleteSubscription: (id: string) => void (subs = subs.filter((x) => x.id !== id)),
  BackupSummary: () => ({ ...mockArchive, Created: "" }),
  BackupStatus: () => archiveJob,
  DisableBackup: () => { archiveJob.Enabled = false; },
  ChooseDestination: () => ({Path: "D:/Backups/SplitWay.splitway-backup", System: false}),
  SaveArchive: (_: string, auto: boolean) => {
    archiveJob.Enabled = auto;
    return {Path: archiveJob.Path, Size: 253952, Warning: ""};
  },
  PreviewBackup: (password: string) => password === "wrong password" ? Promise.reject(new Error("BACKUP_PASSWORD: wrong")) : mockArchive,
  EnableRestoredBackup: () => {archiveJob.Enabled = true;},
  OpenBackupFolder: () => undefined,
  SaveProfileFile: () => true,
  ExportBackup: () => new Promise((ok) => setTimeout(() => ok(true), 400)),
  PickBackup: () => "Splitway.splitway-backup",
  ImportBackup: (password: string) =>
    password === "wrong password"
      ? Promise.reject(new Error("BACKUP_PASSWORD: wrong backup password"))
      : password === "old backup"
        ? Promise.reject(new Error("BAD_REQUEST: This backup is from an older version of Splitway and cannot be restored."))
      : { profiles: 3, policies: 2, lists: 4 },
  ExportLogs: () => "",
  SaveTextFile: () => true,
  SendSampleNotification: () => undefined,
  GetSettings: () => ({ ...settings }),
  SetSettings: (change: Record<string, unknown>) => {
    Object.assign(settings, change);
    if ("updateCheck" in change || "autoDownload" in change) syncDownload();
    if ("updateCheck" in change) emit("release.changed", null);
    return { ...settings };
  },
  Explain: (profileId: string, kind: string, link: string) => {
    const mode = policyOf(profileId)?.mode ?? "off";
    // Like the service: a link is checked by its host.
    let value = link;
    try {
      if (kind === "domain") value = new URL(link.includes("://") ? link : `http://${link}`).hostname;
    } catch {
      /* not a link: checked as typed */
    }
    const listed = direct.some((d) => value.endsWith(d)) || kind === "ip";
    const bypass = mode === "whitelist" ? !listed : mode === "blacklist" && listed;
    return {
      target: value,
      action: bypass ? "bypass" : "tunnel",
      matchedRule:
        listed && mode !== "off"
          ? {
              kind: "domainWildcard",
              value: kind === "ip" ? "203.0.113.0/24" : `*.${value}`,
            }
          : undefined,
      resolvedIPs: kind === "domain" ? ["203.0.113.7"] : undefined,
      sharedIPWarning: value === "ozon.ru" ? "Other sites on 203.0.113.7 follow this rule too." : undefined,
    };
  },
  OpenTextFile: () => "*.example.org\nnot a rule\n",
  ImportRules: (listId: string, text: string, mode: string): ImportResult => {
    const list = lists[listId];
    const rules = mode === "replace" ? [] : [...list.rules];
    const result: ImportResult = { added: 0, skipped: 0, errors: [] };
    for (const [line, raw] of text.split(/\r?\n/).entries()) {
      if (raw.trim().startsWith("#")) continue;
      const marker = raw.search(/[ \t]#/);
      const content = marker < 0 ? raw : raw.slice(0, marker);
      const comment = marker < 0 ? undefined : raw.slice(marker + 2).trim();
      const parts = content.split(",");
      for (const [entry, part] of parts.entries()) {
        const value = part.trim().toLowerCase().replace(/\.$/, "");
        if (!value) continue;
        const kind = value.startsWith("*.") ? "domainWildcard" : "domain";
        if (!/^(\*\.)?[\p{L}\p{N}-]+(\.[\p{L}\p{N}-]+)+$/u.test(value)) {
          result.errors.push({ line: line + 1, entry: parts.length > 1 ? entry + 1 : undefined, message: "invalid hostname" });
        } else if (rules.some((r) => r.kind === kind && r.value === value)) {
          result.skipped++;
        } else {
          rules.push({ kind, value, comment });
          result.added++;
        }
      }
    }
    lists[listId] = { ...list, rules };
    return result;
  },
  Release: () => releaseVisible && settings.updateCheck === "on" ? demoRelease : null,
  CheckReleaseNow: () => {
    if (updates === "error") throw new Error("UPDATE_CHECK_FAILED: Could not check for updates.");
    return !installed && updates && updates !== "current" ? demoRelease : null;
  },
  UpdateProgress: () => update,
  UpdateAction: (version: string, action: UpdateAction) => {
    if (installed || !demoRelease.downloadable || version !== demoRelease.version) throw new Error("Update unavailable");
    if (action === "download") startDownload(false);
    else if (action === "cancel") cancelDownload();
    else if (action === "install" && update.phase === "ready") {
      showUpdate("installing", 100);
      setTimeout(finishInstall, 1200);
    }
  },
  TakeReleaseActivation: () => {
    const offer = activatedRelease;
    activatedRelease = null;
    return offer;
  },
  OpenRelease: () => emit("mock.release", demoRelease.version),
  DismissRelease: (version: string, skip: boolean) => {
    if (skip) {
      settings.skippedVersion = version;
      cancelDownload();
    }
    releaseVisible = false;
    if (!installed && update.phase !== "reboot") emit("mock.dismiss", skip);
    emit("release.changed", null);
  },
  ListPresets: () => presets.map((preset) => ({ ...preset })),
  CheckPresetUpdates: catalogResult,
  CheckPresetUpdatesNow: async () => {
    manuallyChecked = true;
    await new Promise((resolve) => setTimeout(resolve, 350));
    return catalogResult();
  },
  SavePresetUpdate: () => { updatedPreset.version = "2"; },
  PreviewPreset: previewPreset,
  PendingPresetPolicies: () => {
    const preview = previewPolicies(updatedPreset.id);
    return preview.policies.length ? { [updatedPreset.id]: preview } : {};
  },
  PreviewPresetPolicies: previewPolicies,
  ConfirmPresetPolicies: (presetId: string, revision: string) => {
    const affected = Object.values(lists).map((list) => ({ list, preview: previewPreset(list.id, presetId) }));
    if (revision !== JSON.stringify(affected.map(({ preview }) => preview.revision))) {
      throw new Error("PRESET_STALE: the preset or its policies changed");
    }
    for (const { list, preview } of affected) {
      if (preview.changed) {
        list.rules = list.rules.map((rule) => rule.source === presetId && rule.value === "old.example" ? { ...rule, value: "new.example" } : rule);
      }
    }
  },
  ConfirmPreset: (listId: string, presetId: string, revision: string) => {
    const preview = previewPreset(listId, presetId);
    if (revision !== preview.revision) throw new Error("PRESET_STALE: the preset or policy changed");
    const list = lists[listId];
    lists[listId] = { ...list, rules: list.rules.map((r) => r.source === presetId && r.value === "old.example" ? { ...r, value: "new.example" } : r) };
    return { list: lists[listId], added: preview.added, removed: preview.removed, skipped: 0 };
  },
  ApplyPreset: (listId: string, presetId: string) => {
    const l = lists[listId];
    const kept = l.rules.filter((r) => r.source !== presetId);
    const added = presetRules.map((value) => ({ kind: "domain", value, source: presetId }));
    lists[listId] = { ...l, rules: [...kept, ...added] };
    return { list: lists[listId], added: added.length, skipped: 0, removed: l.rules.length - kept.length };
  },
  // ?clip=1: the clipboard holds a profile.
  ClipboardOffer: () => q.get("clip") === "1",
  DismissClipboard: () => null,
  ImportClipboard: () => profiles[0],
  PickExecutable: () => "C:\\Program Files\\Telegram Desktop\\Telegram.exe",
};

// ?checks=a,b,c types each target into the Status check field after load, for screenshots.
const checks = q.get("checks")?.split(",") ?? [];
const tick = () => new Promise((r) => setTimeout(r, 10));
void (async () => {
  for (const value of checks) {
    let input: HTMLInputElement | null = null;
    while (!(input = document.getElementById("check-target") as HTMLInputElement | null)) await tick();
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, value);
    input.dispatchEvent(new Event("input", { bubbles: true }));
    await tick();
    input.form?.requestSubmit();
    while (input.value) await tick(); // the field clears once the check is answered
  }
})();
// ?tab= opens a section once the shell has rendered.
const tab = q.get("tab");
if (tab)
  void (async () => {
    let el: HTMLElement | null = null;
    while (!(el = document.getElementById(`tab-${tab}`))) await tick();
    el.click();
  })();
const steps = q.get("do")?.split(";").filter(Boolean) ?? [];
const named = (sel: string, name: string) =>
  [...document.querySelectorAll<HTMLElement>(sel)].find(
    (e) =>
      e.getClientRects().length > 0 && // skip controls in hidden panels
      [e.getAttribute("aria-label"), e.getAttribute("placeholder"), e.textContent?.trim()].some((t) => t?.startsWith(name)),
  );
if (steps.length)
  void (async () => {
    for (const step of steps) {
      const [verb, arg = ""] = [step.slice(0, step.indexOf(":")), step.slice(step.indexOf(":") + 1)];
      if (verb === "scroll") {
        await new Promise((r) => setTimeout(r, 300));
        const panel = document.querySelector(".panel:not([hidden])");
        const scroller = panel?.querySelector(".pol-main") ?? panel;
        if (scroller) scroller.scrollTop = arg === "end" ? scroller.scrollHeight : Number(arg);
        continue;
      }
      const [name, text] = arg.split("=");
      let el: HTMLElement | undefined;
      for (let i = 0; i < 300 && !(el = named(verb === "click" ? "button" : "input, textarea, select", name)); i++) await tick();
      if (!el) continue;
      if (verb === "click") el.click();
      if (verb === "focus") el.focus();
      if (verb === "fill") {
        Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(el, text);
        el.dispatchEvent(new Event("input", { bubbles: true }));
      }
      await new Promise((r) => setTimeout(r, 100));
    }
  })();
// Screenshots should not catch anything mid-animation.
if (checks.length || steps.length) document.head.insertAdjacentHTML("beforeend", "<style>*{animation:none!important}</style>");

const settings = {
  startWithWindows: true,
  connectOnStart: false,
  muteNotifications: false,
  language: q.get("lang") ?? "system",
  updateCheck: updates ? "on" : "unset",
  autoDownload: q.get("autoDownload") === "1",
  skippedVersion: "",
  lastUpdateCheck: "",
  lastUpdateSuccess: "",
  updateFailureCount: 0,
  updateRetryAfter: "",
  presetUpdates: !!updates && q.get("presetAuto") !== "0",
  keepRunning: false,
};

export const Call = {
  ByName: async (name: string, ...args: unknown[]) => {
    const fn = handlers[name.replace("main.VPN.", "")];
    await new Promise((r) => setTimeout(r, 5));
    return fn ? fn(...args) : null;
  },
};

const listeners = new Map<string, Set<(e: { data: unknown }) => void>>();
function emit(name: string, data: unknown) {
  listeners.get(name)?.forEach((fn) => fn({ data }));
}

if (q.get("package") === "ready") showUpdate("ready", 100);
syncDownload();

// A connected mock feeds session.traffic like the service, once a second, after a burst that fills the
// speed chart's five minutes at once (?traffic=0 starts it empty).
if (state === "Connected" || state === "Reconnecting")
  void (async () => {
    let up = 222_298_112;
    let down = 1_503_238_553;
    let t = 0;
    const next = () => {
      t++;
      const wave = 0.5 + 0.5 * Math.sin(t / 23) * Math.sin(t / 7);
      const burst = t % 90 > 70 ? 2_600_000 : 0; // a download now and then
      down += Math.round(180_000 + 900_000 * wave + burst);
      up += Math.round(24_000 + 90_000 * wave * Math.abs(Math.sin(t / 5)));
      emit("session.traffic", { bytesUp: up, bytesDown: down });
    };
    while (!document.querySelector(".traffic")) await tick(); // the chart subscribes once it is on the page
    await new Promise((r) => setTimeout(r, 50));
    if (q.get("traffic") !== "0") for (let i = 0; i < 300; i++) next();
    setInterval(next, 1000);
  })();

export const Events = {
  On: (name: string, fn: (e: { data: unknown }) => void) => {
    if (!listeners.has(name)) listeners.set(name, new Set());
    listeners.get(name)!.add(fn);
    return () => listeners.get(name)!.delete(fn);
  },
};

const archiveJob = {Enabled:false, Last:new Date().toISOString(), Path:"D:/Backups/SplitWay.splitway-backup", Problem:""};
const mockArchive = {Profiles:["Home","Office","WireGuard"], Policies:["Work","Home"], Lists:["Work","Home"], Created:archiveJob.Last, Version:"1.3.21", Clean:false};
