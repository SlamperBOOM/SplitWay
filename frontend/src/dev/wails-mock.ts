// Stand-in for @wailsio/runtime under `vite --mode mock` (vite.config.ts), so the GUI can be
// designed and checked in a browser without the Go bridge and the service. Never in a build.
// The URL picks the scene: ?state=Connected|Disconnected|Connecting|Reconnecting|Failed
// &mode=blacklist|whitelist|off &ks=0 (kill switch off) &link=down &profiles=0 &long=1
// &tab=profiles|rules|settings &rules=0 (empty lists) &many=1 (1200 rules)
// &do=step;step… after load, for screenshots: click:<button name>, fill:<field name>=<text>,
// focus:<field name>, scroll:<px>|end. A name is an aria-label, placeholder or text, matched by prefix.
const q = new URLSearchParams(location.search);
const state = q.get("state") ?? "Connected";
const long = q.get("long") === "1";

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
          name: "Phone hotspot test",
          protocol: "amneziawg",
          policyId: "pol1",
          killSwitch: false,
          createdAt: "",
          updatedAt: "",
          server: "203.0.113.40:443",
        },
      ];

let policy = {
  id: "pol1",
  name: "Default",
  mode: q.get("mode") ?? "blacklist",
  blacklistListId: "l1",
  whitelistListId: "l2",
  allowLocalNetwork: true,
};
const office = {
  id: "pol2",
  name: "Office",
  mode: "whitelist",
  blacklistListId: "l1",
  whitelistListId: "l3",
  allowLocalNetwork: false,
};
const lists: Record<
  string,
  {
    id: string;
    name: string;
    rules: { kind: string; value: string; comment?: string }[];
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
    rules: [{ kind: "domainWildcard", value: "*.youtube.com" }],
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
    lastError:
      state === "Reconnecting" || state === "Failed"
        ? {
            code: "HANDSHAKE_TIMEOUT",
            message: "The server did not answer the handshake within 15 s.",
          }
        : undefined,
  }),
  GetPolicy: (id: string) => (id === "pol2" ? office : policy),
  ListPolicies: () => [policy, office],
  GetRuleList: (id: string) => (q.get("rules") === "0" ? { ...lists[id], rules: [] } : lists[id]),
  SavePolicy: (p: typeof policy) => (p.id === "pol2" ? Object.assign(office, p) : (policy = p)),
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
  ExportLogs: () => "",
  SaveTextFile: () => true,
  GetSettings: () => ({ startWithWindows: true, connectOnStart: false }),
  Explain: (_p: string, kind: string, value: string) => {
    const listed = direct.some((d) => value.endsWith(d)) || kind === "ip";
    const bypass = policy.mode === "whitelist" ? !listed : policy.mode === "blacklist" && listed;
    return {
      action: bypass ? "bypass" : "tunnel",
      matchedRule:
        listed && policy.mode !== "off"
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
  ImportRules: () => ({
    added: 3,
    skipped: 1,
    errors: [
      { line: 4, message: 'unknown rule type "hostt"' },
      { line: 9, message: 'invalid CIDR "10.0.0.0/33"' },
    ],
  }),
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
        const main = document.querySelector("main")!;
        main.scrollTop = arg === "end" ? main.scrollHeight : Number(arg);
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
// Screenshots of placed stations should not catch them mid-fade.
if (checks.length || steps.length) document.head.insertAdjacentHTML("beforeend", "<style>*{animation:none!important}</style>");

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
