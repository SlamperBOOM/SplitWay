import { useCallback, useEffect, useState, type KeyboardEvent, type ReactNode } from "react";
import { api, message, on, type ErrorInfo, type Link, type Profile, type Status as SessionStatus } from "./api";
import { Policy } from "./views/Policy";
import { Profiles } from "./views/Profiles";
import { Settings } from "./views/Settings";
import { Status } from "./views/Status";
import { errorText, setLanguage, t, useLang } from "./i18n";
import "./styles.css";

type Tab = "status" | "profiles" | "rules" | "settings";
const tabs: Tab[] = ["status", "profiles", "rules", "settings"];

const idle: SessionStatus = { state: "Disconnected", bytesUp: 0, bytesDown: 0, attempt: 0 };

export function App() {
  useLang(); // a language change re-renders the whole window
  const [link, setLink] = useState<Link>({ up: false });
  const [profiles, setProfiles] = useState<Profile[]>([]);
  const [status, setStatus] = useState<SessionStatus>(idle);
  // lastError stays visible until the user dismisses it (data-model: Failed is transient).
  const [error, setError] = useState<string>();
  const [startError, setStartError] = useState<string>();
  const [failover, setFailover] = useState<{ from: string; to: string }>();
  const [tab, setTab] = useState<Tab>("status");

  // Arrow keys move between tabs (WAI-ARIA tabs pattern, automatic activation).
  const moveTab = (e: KeyboardEvent) => {
    const i = tabs.indexOf(tab);
    const to = e.key === "ArrowRight" ? i + 1 : e.key === "ArrowLeft" ? i - 1 : e.key === "Home" ? 0 : e.key === "End" ? tabs.length - 1 : -2;
    if (to === -2) return;
    e.preventDefault();
    const next = tabs[(to + tabs.length) % tabs.length];
    setTab(next);
    document.getElementById(`tab-${next}`)?.focus();
  };

  const refresh = useCallback(async () => {
    try {
      const [ps, st, set] = await Promise.all([api.listProfiles(), api.status(), api.getSettings()]);
      setProfiles(ps);
      setStatus(st);
      setLanguage(set.language);
    } catch {
      /* the link banner explains an unreachable service */
    }
  }, []);

  useEffect(() => {
    void api.link().then(setLink);
    const offs = [
      on<Link>("service.link", (l) =>
        setLink((prev) => {
          // A start the GUI asked for ran out of time: say so next to the button (T142).
          if (prev.starting && !l.starting && !l.up) setStartError(t("app.startTimeout"));
          if (l.starting || l.up) setStartError(undefined);
          return l;
        }),
      ),
      on<SessionStatus & { error?: ErrorInfo }>("session.state", (e) => {
        setStatus((s) => ({ ...s, state: e.state, profileId: e.profileId, attempt: e.attempt, lastError: e.error ?? s.lastError }));
        // Reconnect attempt errors are shown in the Reconnecting banner, not as a failure.
        if (e.error && e.state !== "Reconnecting") setError(errorText(e.error.code, e.error.message));
        if (e.state === "Connected") {
          setError(undefined);
          void api.status().then(setStatus); // the event has no start time; the session timer needs it
        }
      }),
      on<{ bytesUp: number; bytesDown: number }>("session.traffic", (t) => setStatus((s) => ({ ...s, ...t }))),
      on<{ from: string; to: string }>("session.failover", setFailover),
    ];
    return () => offs.forEach((off) => off());
  }, []);

  useEffect(() => {
    if (link.up) void refresh();
  }, [link.up, refresh]);

  // Clipboard offer (US4): checked when the window gains focus; nothing is sent until "Import".
  const [clip, setClip] = useState<{ kind: "offer" | "done" | "error"; text: string }>();
  useEffect(() => {
    if (!link.up) return;
    const check = () =>
      void api.clipboardOffer().then(
        (yes) => setClip((c) => (yes ? { kind: "offer", text: t("clip.offer") } : c?.kind === "offer" ? undefined : c)),
        () => undefined,
      );
    check();
    window.addEventListener("focus", check);
    return () => window.removeEventListener("focus", check);
  }, [link.up]);
  const importClip = async () => {
    try {
      const p = await api.importClipboard();
      setClip({ kind: "done", text: t("clip.imported", { name: p.name }) });
      void refresh();
    } catch (e) {
      setClip({ kind: "error", text: message(e) });
    }
  };

  const panel = (id: Tab, body: ReactNode) => (
    <div role="tabpanel" id={`panel-${id}`} aria-labelledby={`tab-${id}`} hidden={tab !== id} className={`panel panel-${id}`}>
      {body}
    </div>
  );

  return (
    <>
      <header className="topbar">
        <span className="brand">CustomVPNClient</span>
        <div role="tablist" aria-label={t("app.sections")} className="nav" onKeyDown={moveTab}>
          {tabs.map((id) => (
            <button
              key={id}
              id={`tab-${id}`}
              role="tab"
              aria-selected={tab === id}
              aria-controls={`panel-${id}`}
              tabIndex={tab === id ? 0 : -1}
              className="nav-tab"
              onClick={() => setTab(id)}
            >
              {t(`tab.${id}`)}
            </button>
          ))}
        </div>
        <span className={`service ${link.up ? "up" : "down"}`}>{link.up ? t("app.serviceRunning") : t("app.serviceStopped")}</span>
      </header>
      <main>
        {!link.up && link.starting && (
          <div className="banner warn service-banner" role="status">
            <span className="spinner" aria-hidden="true" />
            <span>{t("app.starting")}</span>
          </div>
        )}
        {!link.up && !link.starting && (
          <div className="banner warn service-banner" role="status">
            <span>{link.reason === "INSUFFICIENT_RIGHTS" ? t("app.noRights") : t("app.serviceDown")}</span>
            {link.reason !== "INSUFFICIENT_RIGHTS" && (
              <button
                onClick={() => {
                  setStartError(undefined);
                  api.startService().catch((e) => setStartError(message(e)));
                }}
              >
                {t("app.startService")}
              </button>
            )}
            {startError && <span className="muted">{startError}</span>}
          </div>
        )}
        {link.up && clip && (
          <div className={`banner ${clip.kind === "error" ? "error" : clip.kind === "done" ? "done" : "warn"} service-banner`} role="status">
            <span>{clip.text}</span>
            {clip.kind === "offer" && <button onClick={() => void importClip()}>{t("clip.import")}</button>}
            <button
              className="link"
              onClick={() => {
                if (clip.kind === "offer") void api.dismissClipboard();
                setClip(undefined);
              }}
            >
              {t("common.dismiss")}
            </button>
          </div>
        )}
        {link.up && failover && (
          <div className="banner warn service-banner" role="status">
            <span>
              {t("app.failover", {
                from: profiles.find((p) => p.id === failover.from)?.name ?? failover.from,
                to: profiles.find((p) => p.id === failover.to)?.name ?? failover.to,
              })}
            </span>
            <button className="link" onClick={() => setFailover(undefined)}>
              {t("common.dismiss")}
            </button>
          </div>
        )}
        {link.up && (
          <>
            {panel(
              "status",
              <Status
                status={status}
                profiles={profiles}
                error={error}
                visible={tab === "status"}
                onDismissError={() => setError(undefined)}
                onOpenProfiles={() => setTab("profiles")}
              />,
            )}
            {panel("profiles", <Profiles profiles={profiles} status={status} visible={tab === "profiles"} onChanged={refresh} />)}
            {panel(
              "rules",
              profiles.length > 0 ? (
                <Policy profiles={profiles} status={status} onProfilesChanged={refresh} onOpenStatus={() => setTab("status")} />
              ) : (
                <div className="screen">
                  <div className="screen-head">
                    <div className="screen-title">
                      <h1>{t("tab.rules")}</h1>
                    </div>
                  </div>
                  <div className="profiles-empty">
                    <h2>{t("common.noProfiles")}</h2>
                    <p className="muted">{t("app.rulesNeedProfile")}</p>
                    <button onClick={() => setTab("profiles")}>{t("app.openProfiles")}</button>
                  </div>
                </div>
              ),
            )}
            {panel("settings", <Settings onChanged={() => void refresh()} />)}
          </>
        )}
      </main>
    </>
  );
}
