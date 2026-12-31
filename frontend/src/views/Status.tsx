import { useEffect, useState } from "react";
import { api, isProxy, linux, message, on, protocolLabel, type Operation, type ErrorInfo, type Explanation, type Policy, type Profile, type RuleList, type Status as SessionStatus } from "../api";
import { errorText, t } from "../i18n";
import { TrackPlan, type Track } from "./TrackPlan";
import { TrafficChart } from "./TrafficChart";

const duration = (since?: string) => {
  if (!since) return "";
  const s = Math.max(0, Math.floor((Date.now() - Date.parse(since)) / 1000));
  const two = (n: number) => String(n).padStart(2, "0");
  return `${Math.floor(s / 3600)}:${two(Math.floor(s / 60) % 60)}:${two(s % 60)}`;
};

type Kind = "domain" | "ip" | "app";
// The latest check, shown as a sentence under the form.
interface Checked {
  value: string;
  kind: Kind;
  result: Explanation;
}

const kindOf = (v: string): Kind => {
  if (linux && v.startsWith("/")) return "app";
  if (/^[\d.]+(\/\d+)?$|^[0-9a-f:]+:[0-9a-f:]*(\/\d+)?$/i.test(v)) return "ip";
  return !v.includes("://") && /[\\/].*\.exe$/i.test(v) ? "app" : "domain";
};

interface Props {
  networkBlocked: boolean;
  operation: Operation;
  status: SessionStatus;
  profiles: Profile[];
  error?: string;
  visible: boolean;
  onDismissError: () => void;
  onOpenProfiles: () => void;
}

export function Status({ networkBlocked, operation, status, profiles, error, visible, onDismissError, onOpenProfiles }: Props) {
  const busy = !!operation.kind;
  const stopping = operation.kind === "disconnect" || operation.kind === "cancel";
  const [actionError, setActionError] = useState<string>();
  const [warning, setWarning] = useState<string>();
  const [chosen, setChosen] = useState<string>();
  const [policy, setPolicy] = useState<Policy>();
  const [list, setList] = useState<RuleList>();
  const [shown, setShown] = useState<Checked>();
  const [target, setTarget] = useState("");
  const [checkError, setCheckError] = useState<string>();
  const [, tick] = useState(0);

  const active = profiles.find((p) => p.id === status.profileId);
  const selected = profiles.find((p) => p.id === chosen) ?? active ?? profiles[0];
  const s = status.state;
  const running = s === "Connecting" || s === "Connected" || s === "Reconnecting";
  const onActive = running && selected?.id === status.profileId;
  const shownError = actionError ?? error;
  const lastError = status.lastError && errorText(status.lastError.code, status.lastError.message);

  // A failover or tray switch can change the active profile without a UI command.
  useEffect(() => {
    if (running) {
      setChosen(undefined);
      setShown(undefined);
      setCheckError(undefined);
    }
  }, [running, status.profileId]);

  useEffect(() => on<ErrorInfo>("warning", (w) => setWarning(errorText(w.code, w.message))), []);
  useEffect(() => {
    if (s !== "Connected") return;
    const timer = setInterval(() => tick((n) => n + 1), 1000);
    return () => clearInterval(timer);
  }, [s]);

  // The plan describes the running session's profile, else the picked one; refetch when Status comes back into view.
  const policyId = (running ? active : selected)?.policyId;
  useEffect(() => {
    if (linux) {
      setShown(undefined);
      setCheckError(undefined);
    }
  }, [selected?.id, policyId, visible]);
  useEffect(() => {
    if (!visible) return;
    if (!policyId) {
      // No policy: everything through the VPN.
      setPolicy(undefined);
      setList(undefined);
      return;
    }
    let live = true;
    const load = async () => {
      try {
        const p = await api.getPolicy(policyId);
        const l = await api.getRuleList(p.listId);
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
    setActionError(undefined);
    try {
      await fn();
    } catch (e) {
      setActionError(message(e));
    }
  };

  const check = async (value: string) => {
    if (!selected || !value) return;
    setCheckError(undefined);
    const kind = kindOf(value);
    try {
      const result = await api.explain(selected.id, kind, value);
      // A link to an address comes back as that address: show it as one.
      setShown({ value: result.target ?? value, kind: kind === "domain" && result.target ? kindOf(result.target) : kind, result });
      setTarget("");
    } catch (e) {
      setCheckError(message(e));
    }
  };

  if (profiles.length === 0) {
    return (
      <div className="status-empty">
        {linux && shownError && <p className="banner error" role="alert">{shownError}</p>}
        <h1>{t("common.noProfiles")}</h1>
        <p>{t("status.emptyText")}</p>
        <button onClick={onOpenProfiles}>{t("status.importProfile")}</button>
      </div>
    );
  }

  // Tracks: the heavy one carries "everything else"; listed rules ride the other.
  const mode = policyId ? (policy?.mode ?? "blacklist") : "off";
  const rules = list ? `${t("count.rules", { n: list.rules.length })} · ${list.name}` : t("plan.listedRules");
  const killSwitch = (running ? active : selected)?.killSwitch ?? true;
  const blocked = s === "Reconnecting" && killSwitch;
  const vpnUp = s === "Connected" || blocked;

  const vpn: Track = { title: t("plan.vpn"), note: "", look: "idle", heavy: false };
  const direct: Track = { title: t("plan.direct"), note: "", look: "ink", heavy: false };
  const policyNotes = () => {
    if (mode === "whitelist") return { v: list?.rules.length === 0 ? t("plan.noRulesVpn") : rules, d: t("plan.everythingElse") };
    if (mode === "off") return { v: t("plan.everything"), d: t("plan.localOnly") };
    return { v: t("plan.everythingElse"), d: `${rules}${t("plan.plusLocal")}` };
  };
  const n = policyNotes();
  if (s === "Connected") {
    Object.assign(vpn, { note: n.v, look: "go", heavy: mode !== "whitelist" });
    Object.assign(direct, { note: n.d, heavy: mode === "whitelist" });
  } else if (s === "Connecting") {
    Object.assign(vpn, { note: t("state.Connecting"), look: "wait" });
    Object.assign(direct, { note: n.d });
  } else if (blocked) {
    Object.assign(vpn, { note: t("status.blockedNote"), look: "blocked", heavy: mode !== "whitelist" });
    Object.assign(direct, { note: n.d });
  } else if (s === "Reconnecting") {
    Object.assign(vpn, { note: t("status.downReconnecting"), look: "wait" });
    Object.assign(direct, { note: t("status.everythingUntil"), heavy: true });
  } else {
    Object.assign(vpn, { note: t("status.notConnected") });
    Object.assign(direct, { note: t("plan.everything"), heavy: true });
  }

  const connecting = operation.kind === "connect" || s === "Connecting";
  const motion = stopping ? "reverse" : connecting || s === "Reconnecting" ? "forward" : undefined;
  const label = operation.kind === "cancel" ? "Cancelling" : stopping ? "Disconnecting" : connecting ? "Connecting" : s;
  if (motion && !blocked) Object.assign(vpn, { note: t(`state.${label}`), look: "wait" });

  const lamp = running ? (s === "Connected" ? "go" : blocked ? "blocked" : "wait") : s === "Failed" ? "blocked" : "off";
  const subtitle = (() => {
    if (s === "Reconnecting") {
      const why = lastError ? `: ${lastError}` : "";
      return `${active ? `${active.name} · ` : ""}${t("status.attempt", { n: status.attempt })}${why}`;
    }
    if (running && active) return `${active.name} · ${protocolLabel(active)}${s === "Connected" ? ` · ${duration(status.startedAt)}` : ""}`;
    if (s === "Failed" && lastError) return lastError;
    return t("status.directNow");
  })();

  return (
    <div className="status">
      <div className="state-bar">
        <span className={`lamp lamp-${networkBlocked ? "blocked" : lamp}`} aria-hidden="true" />
        <div className="state-text" role="status">
          <h1>{networkBlocked ? t("linux.blockedTitle") : t(`state.${label}`)}</h1>
          {!networkBlocked && (
            <p>
              <span className="state-sub" title={subtitle}>
                {subtitle}
              </span>
              <span className="ks-inline">
                <span className={`lamp small lamp-${killSwitch ? "go" : "off"}`} aria-hidden="true" />
                {killSwitch ? t("status.ksOn") : t("status.ksOffShort")}
              </span>
            </p>
          )}
        </div>
        <div className="state-actions">
          <select aria-label={t("common.profile")} value={selected?.id} onChange={(e) => setChosen(e.target.value)} disabled={busy}>
            {profiles.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name} · {protocolLabel(p)}
              </option>
            ))}
          </select>
          {!networkBlocked && !onActive && !connecting && !stopping && selected && (
            <button onClick={() => void act(() => api.connect(selected.id))} disabled={busy || (linux && s === "Reconnecting")}>
              {t("common.connect")}
            </button>
          )}
          {!networkBlocked && (running || connecting || stopping) && (
            <button
              className={onActive || connecting ? undefined : "secondary"}
              onClick={() => void act(() => (s === "Reconnecting" ? api.cancelReconnect() : api.disconnect()))}
              disabled={stopping}
            >
              {s === "Reconnecting" ? t("status.stopReconnecting") : connecting || operation.kind === "cancel" ? t("common.cancel") : t("common.disconnect")}
            </button>
          )}
        </div>
      </div>

      {blocked && (
        <div className="banner warn" role="status">
          <span>{t("status.ksBlocked")}</span>
        </div>
      )}
      {s === "Reconnecting" && !killSwitch && (
        <div className="banner warn" role="status">
          <span>{t("status.ksOff")}</span>
        </div>
      )}
      {warning && (
        <div className="banner warn" role="status">
          <span>{warning}</span>
          <button className="link" onClick={() => setWarning(undefined)}>
            {t("common.dismiss")}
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
            {t("common.dismiss")}
          </button>
        </div>
      )}

      <form
        className="check"
        onSubmit={(e) => {
          e.preventDefault();
          void check(target.trim());
        }}
      >
        <label className="sr-only" htmlFor="check-target">
          {t("status.checkLabel")}
        </label>
        <input id="check-target" placeholder={t("status.checkPlaceholder")} value={target} onChange={(e) => setTarget(e.target.value)} />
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
          {t("status.chooseApp")}
        </button>
        <button type="submit" className="secondary" disabled={!target.trim()}>
          {t("status.check")}
        </button>
      </form>
      <div className="check-result" role="status">
        {checkError && <p className="err">{checkError}</p>}
        {shown && !checkError && (
          <p>
            <strong style={linux ? { overflowWrap: "anywhere" } : undefined}>{!linux && shown.kind === "app" ? shown.value.split(/[\\/]/).pop() : shown.value}</strong>{" "}
            {shown.result.action === "tunnel" ? t("status.usesVpn") : t("status.goesDirect")}
            {shown.result.matchedRule ? (
              <>
                {` ${t("status.becauseRule")} `}
                <strong className="rule">{shown.result.matchedRule.value}</strong>
                {shown.result.matchedRule.comment && ` (${shown.result.matchedRule.comment})`}.
              </>
            ) : (
              ` ${t("status.noRule")}`
            )}
            {shown.kind === "domain" && (
              <span className="muted"> {t("status.resolvesTo", { ips: shown.result.resolvedIPs?.length ? shown.result.resolvedIPs.join(", ") : t("status.lookupFailed") })}</span>
            )}
            {shown.result.sharedIPWarning && <span className="warn-text"> {shown.result.sharedIPWarning}</span>}
          </p>
        )}
      </div>

      {!networkBlocked && <TrackPlan motion={motion} vpn={vpn} direct={direct} pointsTo={vpnUp ? "vpn" : "direct"} />}

      {!networkBlocked && (
        <TrafficChart
          key={status.trafficEpoch ?? status.profileId}
          state={s}
          proxy={isProxy(active) || status.trafficEpoch ? status : undefined}
          totals={s === "Connected" ? { down: status.bytesDown, up: status.bytesUp } : undefined}
        />
      )}
    </div>
  );
}
