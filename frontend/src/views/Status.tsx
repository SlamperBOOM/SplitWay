import { useEffect, useState } from "react";
import { api, formatBytes, message, on, type ErrorInfo, type Policy, type Profile, type RuleList, type Status as SessionStatus } from "../api";
import { TrackPlan, type Station, type Track } from "./TrackPlan";
import { TrafficChart } from "./TrafficChart";

const labels: Record<SessionStatus["state"], string> = {
  Disconnected: "Disconnected",
  Connecting: "Connecting…",
  Connected: "Connected",
  Reconnecting: "Reconnecting…",
  Failed: "Connection failed",
};
const modeLabel = { off: "Off (no split)", blacklist: "Blacklist", whitelist: "Whitelist" };
const protocolLabel = (p: Profile) => (p.protocol === "amneziawg" ? "AmneziaWG" : "OpenVPN");

const duration = (since?: string) => {
  if (!since) return "";
  const s = Math.max(0, Math.floor((Date.now() - Date.parse(since)) / 1000));
  const two = (n: number) => String(n).padStart(2, "0");
  return `${Math.floor(s / 3600)}:${two(Math.floor(s / 60) % 60)}:${two(s % 60)}`;
};

// IPv4, IPv6 and CIDR look like addresses; a path to an .exe is an app; the rest is a domain.
const kindOf = (v: string): Station["kind"] => (/^[\d.]+(\/\d+)?$|^[0-9a-f:]+:[0-9a-f:]*(\/\d+)?$/i.test(v) ? "ip" : /[\\/].*\.exe$/i.test(v) ? "app" : "domain");

interface Props {
  status: SessionStatus;
  profiles: Profile[];
  error?: string;
  visible: boolean;
  onDismissError: () => void;
  onOpenProfiles: () => void;
}

let nextStation = 1;

export function Status({ status, profiles, error, visible, onDismissError, onOpenProfiles }: Props) {
  const [busy, setBusy] = useState(false);
  const [actionError, setActionError] = useState<string>();
  const [warning, setWarning] = useState<string>();
  const [chosen, setChosen] = useState<string>();
  const [policy, setPolicy] = useState<Policy>();
  const [list, setList] = useState<RuleList>();
  const [stations, setStations] = useState<Station[]>([]);
  const [selectedStation, setSelectedStation] = useState<number>();
  const [target, setTarget] = useState("");
  const [checkError, setCheckError] = useState<string>();
  const [, tick] = useState(0);

  const active = profiles.find((p) => p.id === status.profileId);
  const selected = profiles.find((p) => p.id === chosen) ?? active ?? profiles[0];
  const s = status.state;
  const running = s === "Connecting" || s === "Connected" || s === "Reconnecting";
  const onActive = running && selected?.id === status.profileId;
  const shownError = actionError ?? error;

  useEffect(() => setBusy(false), [s]);
  useEffect(() => on<ErrorInfo>("warning", (w) => setWarning(w.message)), []);
  useEffect(() => {
    if (s !== "Connected") return;
    const t = setInterval(() => tick((n) => n + 1), 1000);
    return () => clearInterval(t);
  }, [s]);

  // The plan describes the running session's profile, else the picked one; refetch when Status comes back into view.
  const policyId = (running ? active : selected)?.policyId;
  useEffect(() => {
    if (!policyId || !visible) return;
    let live = true;
    const load = async () => {
      try {
        const p = await api.getPolicy(policyId);
        const l = await api.getRuleList(p.mode === "whitelist" ? p.whitelistListId : p.blacklistListId);
        if (live) {
          setPolicy(p);
          setList(l);
        }
      } catch {
        /* the Rules tab reports policy errors; the plan keeps its last known state */
      }
    };
    void load();
    const off = on("policy.applied", () => void load());
    return () => {
      live = false;
      off();
    };
  }, [policyId, visible]);

  const act = async (fn: () => Promise<unknown>) => {
    setBusy(true);
    setActionError(undefined);
    try {
      await fn();
    } catch (e) {
      setActionError(message(e));
      setBusy(false);
    }
  };

  const check = async (value: string) => {
    if (!selected || !value) return;
    setCheckError(undefined);
    const kind = kindOf(value);
    try {
      const result = await api.explain(selected.id, kind, value);
      const id = nextStation++;
      // Re-checking a target moves it to the end instead of adding a second station.
      setStations((all) => [...all.filter((x) => x.value !== value), { id, value, kind, result }].slice(-12));
      setSelectedStation(id);
      setTarget("");
    } catch (e) {
      setCheckError(message(e));
    }
  };

  if (profiles.length === 0) {
    return (
      <div className="status-empty">
        <h1>No profiles yet</h1>
        <p>Import a configuration from your server (.conf, .ovpn or a vpn:// link) to connect.</p>
        <button onClick={onOpenProfiles}>Import a profile</button>
      </div>
    );
  }

  // Tracks: the heavy one carries "everything else"; listed rules ride the other.
  const mode = policy?.mode ?? "blacklist";
  const rules = list ? `${list.rules.length} ${list.rules.length === 1 ? "rule" : "rules"} · ${list.name}` : "Listed rules";
  const local = policy?.allowLocalNetwork ? " + local network" : "";
  const killSwitch = (running ? active : selected)?.killSwitch ?? true;
  const blocked = s === "Reconnecting" && killSwitch;
  const vpnUp = s === "Connected" || blocked;

  const vpn: Track = { title: "VPN", note: "", look: "idle", heavy: false };
  const direct: Track = { title: "Direct", note: "", look: "ink", heavy: false };
  const policyNotes = () => {
    if (mode === "whitelist") return { v: rules, d: `Everything else${local}` };
    if (mode === "off") return { v: "Everything", d: policy?.allowLocalNetwork ? "Local network only" : "Nothing" };
    return { v: "Everything else", d: `${rules}${local}` };
  };
  const n = policyNotes();
  if (s === "Connected") {
    Object.assign(vpn, { note: n.v, look: "go", heavy: mode !== "whitelist" });
    Object.assign(direct, { note: n.d, heavy: mode === "whitelist" });
  } else if (s === "Connecting") {
    Object.assign(vpn, { note: "Connecting…", look: "wait" });
    Object.assign(direct, { note: n.d });
  } else if (blocked) {
    Object.assign(vpn, { note: "Blocked until reconnected", look: "blocked", heavy: mode !== "whitelist" });
    Object.assign(direct, { note: n.d });
  } else if (s === "Reconnecting") {
    Object.assign(vpn, { note: "Down, reconnecting", look: "wait" });
    Object.assign(direct, { note: "Everything, until reconnected", heavy: true });
  } else {
    Object.assign(vpn, { note: "Not connected" });
    Object.assign(direct, { note: "Everything", heavy: true });
  }
  if (mode === "off" && direct.note === "Nothing") direct.look = "idle";

  const lamp = running ? (s === "Connected" ? "go" : blocked ? "blocked" : "wait") : s === "Failed" ? "blocked" : "off";
  const subtitle = (() => {
    if (s === "Reconnecting") {
      const why = status.lastError ? `: ${status.lastError.message}` : "";
      return `Attempt ${status.attempt}${why}`;
    }
    if (running && active) return `${active.name} · ${protocolLabel(active)}${s === "Connected" ? ` · ${duration(status.startedAt)}` : ""}`;
    if (s === "Failed" && status.lastError) return status.lastError.message;
    return "Traffic goes directly, not through the VPN";
  })();
  const shown = stations.find((x) => x.id === selectedStation);

  return (
    <div className="status">
      <div className="state-bar">
        <span className={`lamp lamp-${lamp}`} aria-hidden="true" />
        <div className="state-text" aria-live="polite">
          <h1>{labels[s]}</h1>
          <p title={subtitle}>{subtitle}</p>
        </div>
        <div className="state-actions">
          <select aria-label="Profile" value={selected?.id} onChange={(e) => setChosen(e.target.value)} disabled={busy}>
            {profiles.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name} · {protocolLabel(p)}
              </option>
            ))}
          </select>
          {!onActive && selected && (
            <button onClick={() => void act(() => api.connect(selected.id))} disabled={busy || s === "Connecting" || s === "Reconnecting"}>
              Connect
            </button>
          )}
          {running && (
            <button
              className={onActive ? undefined : "secondary"}
              onClick={() => void act(() => (s === "Reconnecting" ? api.cancelReconnect() : api.disconnect()))}
              disabled={busy}
            >
              {s === "Reconnecting" ? "Stop reconnecting" : s === "Connecting" ? "Cancel" : "Disconnect"}
            </button>
          )}
        </div>
      </div>

      {blocked && (
        <div className="banner warn" role="status">
          <span>Kill switch is on: traffic that should use the VPN is blocked until it is back. Listed direct targets still work.</span>
        </div>
      )}
      {s === "Reconnecting" && !killSwitch && (
        <div className="banner warn" role="status">
          <span>Kill switch is off: all traffic goes around the VPN until it is back.</span>
        </div>
      )}
      {warning && (
        <div className="banner warn" role="status">
          <span>{warning}</span>
          <button className="link" onClick={() => setWarning(undefined)}>
            Dismiss
          </button>
        </div>
      )}
      {shownError && (
        <div className="banner error" role="alert">
          <span>{shownError}</span>
          <button
            className="link"
            onClick={() => {
              setActionError(undefined);
              onDismissError();
            }}
          >
            Dismiss
          </button>
        </div>
      )}

      <TrackPlan vpn={vpn} direct={direct} pointsTo={vpnUp ? "vpn" : "direct"} stations={stations} selected={selectedStation} onSelect={setSelectedStation} />

      <form
        className="check"
        onSubmit={(e) => {
          e.preventDefault();
          void check(target.trim());
        }}
      >
        <label className="sr-only" htmlFor="check-target">
          Site, IP address or application to check
        </label>
        <input id="check-target" placeholder="Check where a site or IP goes, e.g. youtube.com" value={target} onChange={(e) => setTarget(e.target.value)} />
        <button
          type="button"
          className="secondary"
          onClick={() =>
            void api
              .pickExecutable()
              .then((p) => (p ? check(p) : undefined))
              .catch((e) => setCheckError(message(e)))
          }
        >
          Choose app…
        </button>
        <button type="submit" className="secondary" disabled={!target.trim()}>
          Check
        </button>
        {stations.length > 0 && (
          <button type="button" className="link" onClick={() => setStations([])}>
            Clear plan
          </button>
        )}
      </form>
      <div className="check-result" role="status">
        {checkError && <p className="err">{checkError}</p>}
        {shown && !checkError && (
          <p>
            <strong>{shown.kind === "app" ? shown.value.split(/[\\/]/).pop() : shown.value}</strong> {shown.result.action === "tunnel" ? "uses the VPN" : "goes direct"}
            {shown.result.matchedRule ? (
              <>
                {" "}
                because of the rule <strong className="rule">{shown.result.matchedRule.value}</strong>
                {shown.result.matchedRule.comment && ` (${shown.result.matchedRule.comment})`}.
              </>
            ) : (
              " because no rule matches."
            )}
            {shown.kind === "domain" && <span className="muted"> Resolves to {shown.result.resolvedIPs?.length ? shown.result.resolvedIPs.join(", ") : "no address (lookup failed)"}.</span>}
            {shown.result.sharedIPWarning && <span className="warn-text"> {shown.result.sharedIPWarning}</span>}
          </p>
        )}
      </div>

      <TrafficChart state={s} />

      <dl className="summary">
        <div>
          <dt>Mode</dt>
          <dd>{policy ? modeLabel[policy.mode] : "—"}</dd>
        </div>
        <div>
          <dt>Rule set</dt>
          <dd title={list && `${list.name}, ${list.rules.length} rules`}>{list && mode !== "off" ? `${list.rules.length} · ${list.name}` : "—"}</dd>
        </div>
        <div>
          <dt>Kill switch</dt>
          <dd>
            <span className={`lamp small lamp-${killSwitch ? "go" : "off"}`} aria-hidden="true" />
            {killSwitch ? "On" : "Off"}
          </dd>
        </div>
        <div>
          <dt>Received</dt>
          <dd>{s === "Connected" ? formatBytes(status.bytesDown) : "—"}</dd>
        </div>
        <div>
          <dt>Sent</dt>
          <dd>{s === "Connected" ? formatBytes(status.bytesUp) : "—"}</dd>
        </div>
      </dl>
    </div>
  );
}
