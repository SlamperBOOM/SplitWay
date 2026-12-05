// Stand-in for @wailsio/runtime under `vite --mode mock` (vite.config.ts), so the GUI can be
// designed and checked in a browser without the Go bridge and the service. Never in a build.
// The URL picks the scene: ?state=Connected|Disconnected|Connecting|Reconnecting|Failed
// &mode=blacklist|whitelist|off &ks=0 (kill switch off) &link=down &profiles=0 &long=1.
const q = new URLSearchParams(location.search);
const state = q.get("state") ?? "Connected";
const long = q.get("long") === "1";

const profiles =
  q.get("profiles") === "0"
    ? []
    : [
        { id: "p1", name: long ? "Дом — Амстердам, резервный сервер провайдера" : "Home — Amsterdam", protocol: "amneziawg", policyId: "pol1", killSwitch: q.get("ks") !== "0", createdAt: "", updatedAt: "" },
        { id: "p2", name: "Office — Frankfurt", protocol: "openvpn", policyId: "pol1", killSwitch: true, createdAt: "", updatedAt: "" },
      ];

const policy = { id: "pol1", name: "Default", mode: q.get("mode") ?? "blacklist", blacklistListId: "l1", whitelistListId: "l2", allowLocalNetwork: true };
const lists: Record<string, { id: string; name: string; rules: { kind: string; value: string; comment?: string }[] }> = {
  l1: { id: "l1", name: long ? "Банки, госуслуги и маркетплейсы" : "Banks and government", rules: Array.from({ length: 128 }, (_, i) => ({ kind: "domainWildcard", value: `*.site${i}.ru` })) },
  l2: { id: "l2", name: "Streaming", rules: [{ kind: "domainWildcard", value: "*.youtube.com" }] },
};

const direct = ["gosuslugi.ru", "sberbank.ru", "ozon.ru"];

const handlers: Record<string, (...a: any[]) => unknown> = {
  Link: () => (q.get("link") === "down" ? { up: false, reason: "SERVICE_STOPPED" } : { up: true }),
  ListProfiles: () => profiles,
  Status: () => ({
    state,
    profileId: state === "Disconnected" ? undefined : "p1",
    startedAt: state === "Connected" ? new Date(Date.now() - 8047_000).toISOString() : undefined,
    bytesUp: 222_298_112,
    bytesDown: 1_503_238_553,
    attempt: state === "Reconnecting" ? 3 : 0,
    lastError: state === "Reconnecting" || state === "Failed" ? { code: "HANDSHAKE_TIMEOUT", message: "The server did not answer the handshake within 15 s." } : undefined,
  }),
  GetPolicy: () => policy,
  ListPolicies: () => [policy],
  GetRuleList: (id: string) => lists[id],
  GetSettings: () => ({ startWithWindows: true, connectOnStart: false }),
  Explain: (_p: string, kind: string, value: string) => {
    const listed = direct.some((d) => value.endsWith(d)) || kind === "ip";
    const bypass = policy.mode === "whitelist" ? !listed : policy.mode === "blacklist" && listed;
    return {
      action: bypass ? "bypass" : "tunnel",
      matchedRule: listed && policy.mode !== "off" ? { kind: "domainWildcard", value: kind === "ip" ? "203.0.113.0/24" : `*.${value}` } : undefined,
      resolvedIPs: kind === "domain" ? ["203.0.113.7"] : undefined,
      sharedIPWarning: value === "ozon.ru" ? "Other sites on 203.0.113.7 follow this rule too." : undefined,
    };
  },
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
    while (input.value) await tick(); // the field clears once the station lands
  }
})();
// Screenshots of placed stations should not catch them mid-fade.
if (checks.length) document.head.insertAdjacentHTML("beforeend", "<style>*{animation:none!important}</style>");

export const Call = {
  ByName: async (name: string, ...args: unknown[]) => {
    const fn = handlers[name.replace("main.VPN.", "")];
    await new Promise((r) => setTimeout(r, 5));
    return fn ? fn(...args) : null;
  },
};

export const Events = {
  On: (_name: string, _fn: (e: { data: unknown }) => void) => () => {},
};
