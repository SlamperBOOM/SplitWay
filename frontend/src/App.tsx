import { useCallback, useEffect, useState, type KeyboardEvent, type ReactNode } from "react";
import { api, message, on, type ErrorInfo, type Link, type Profile, type Status as SessionStatus } from "./api";
import { Policy } from "./views/Policy";
import { Profiles } from "./views/Profiles";
import { Settings } from "./views/Settings";
import { Status } from "./views/Status";
import "./styles.css";

type Tab = "status" | "profiles" | "rules" | "settings";
const tabs: { id: Tab; label: string }[] = [
  { id: "status", label: "Status" },
  { id: "profiles", label: "Profiles" },
  { id: "rules", label: "Rules" },
  { id: "settings", label: "Settings" },
];

const idle: SessionStatus = { state: "Disconnected", bytesUp: 0, bytesDown: 0, attempt: 0 };

export function App() {
  const [link, setLink] = useState<Link>({ up: false });
  const [profiles, setProfiles] = useState<Profile[]>([]);
  const [status, setStatus] = useState<SessionStatus>(idle);
  // lastError stays visible until the user dismisses it (data-model: Failed is transient).
  const [error, setError] = useState<string>();
  const [startError, setStartError] = useState<string>();
  const [tab, setTab] = useState<Tab>("status");

  // Arrow keys move between tabs (WAI-ARIA tabs pattern, automatic activation).
  const moveTab = (e: KeyboardEvent) => {
    const i = tabs.findIndex((t) => t.id === tab);
    const to = e.key === "ArrowRight" ? i + 1 : e.key === "ArrowLeft" ? i - 1 : e.key === "Home" ? 0 : e.key === "End" ? tabs.length - 1 : -2;
    if (to === -2) return;
    e.preventDefault();
    const next = tabs[(to + tabs.length) % tabs.length].id;
    setTab(next);
    document.getElementById(`tab-${next}`)?.focus();
  };

  const refresh = useCallback(async () => {
    try {
      const [ps, st] = await Promise.all([api.listProfiles(), api.status()]);
      setProfiles(ps);
      setStatus(st);
    } catch {
      /* the link banner explains an unreachable service */
    }
  }, []);

  useEffect(() => {
    void api.link().then(setLink);
    const offs = [
      on<Link>("service.link", setLink),
      on<SessionStatus & { error?: ErrorInfo }>("session.state", (e) => {
        setStatus((s) => ({ ...s, state: e.state, profileId: e.profileId, attempt: e.attempt, lastError: e.error ?? s.lastError }));
        // Reconnect attempt errors are shown in the Reconnecting banner, not as a failure.
        if (e.error && e.state !== "Reconnecting") setError(e.error.message);
        if (e.state === "Connected") {
          setError(undefined);
          void api.status().then(setStatus); // the event has no start time; the session timer needs it
        }
      }),
      on<{ bytesUp: number; bytesDown: number }>("session.traffic", (t) => setStatus((s) => ({ ...s, ...t }))),
    ];
    return () => offs.forEach((off) => off());
  }, []);

  useEffect(() => {
    if (link.up) void refresh();
  }, [link.up, refresh]);

  const panel = (id: Tab, body: ReactNode) => (
    <div role="tabpanel" id={`panel-${id}`} aria-labelledby={`tab-${id}`} hidden={tab !== id} className={`panel panel-${id}`}>
      {body}
    </div>
  );

  return (
    <>
      <header className="topbar">
        <span className="brand">CustomVPNClient</span>
        <div role="tablist" aria-label="Sections" className="nav" onKeyDown={moveTab}>
          {tabs.map((t) => (
            <button
              key={t.id}
              id={`tab-${t.id}`}
              role="tab"
              aria-selected={tab === t.id}
              aria-controls={`panel-${t.id}`}
              tabIndex={tab === t.id ? 0 : -1}
              className="nav-tab"
              onClick={() => setTab(t.id)}
            >
              {t.label}
            </button>
          ))}
        </div>
        <span className={`service ${link.up ? "up" : "down"}`}>{link.up ? "Service running" : "Service stopped"}</span>
      </header>
      <main>
        {!link.up && (
          <div className="banner warn service-banner" role="status">
            <span>
              {link.reason === "INSUFFICIENT_RIGHTS"
                ? "This account may not control the VPN service."
                : "The VPN service is not running, so the VPN cannot connect."}
            </span>
            {link.reason !== "INSUFFICIENT_RIGHTS" && (
              <button
                onClick={() => {
                  setStartError(undefined);
                  api.startService().catch((e) => setStartError(message(e)));
                }}
              >
                Start service
              </button>
            )}
            {startError && <span className="muted">{startError}</span>}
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
                      <h1>Rules</h1>
                    </div>
                  </div>
                  <div className="profiles-empty">
                    <h2>No profiles yet</h2>
                    <p className="muted">Rules belong to a profile&apos;s policy. Import a profile first.</p>
                    <button onClick={() => setTab("profiles")}>Open Profiles</button>
                  </div>
                </div>
              ),
            )}
            {panel("settings", <Settings />)}
          </>
        )}
      </main>
    </>
  );
}
