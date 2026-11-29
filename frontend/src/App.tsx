import { useCallback, useEffect, useState } from "react";
import { api, message, on, type ErrorInfo, type Link, type Profile, type Status as SessionStatus } from "./api";
import { Policy } from "./views/Policy";
import { Profiles } from "./views/Profiles";
import { Settings } from "./views/Settings";
import { Status } from "./views/Status";
import "./styles.css";

const idle: SessionStatus = { state: "Disconnected", bytesUp: 0, bytesDown: 0, attempt: 0 };

export function App() {
  const [link, setLink] = useState<Link>({ up: false });
  const [profiles, setProfiles] = useState<Profile[]>([]);
  const [status, setStatus] = useState<SessionStatus>(idle);
  // lastError stays visible until the user dismisses it (data-model: Failed is transient).
  const [error, setError] = useState<string>();
  const [startError, setStartError] = useState<string>();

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
        if (e.state === "Connected") setError(undefined);
      }),
      on<{ bytesUp: number; bytesDown: number }>("session.traffic", (t) => setStatus((s) => ({ ...s, ...t }))),
    ];
    return () => offs.forEach((off) => off());
  }, []);

  useEffect(() => {
    if (link.up) void refresh();
  }, [link.up, refresh]);

  return (
    <main>
      <header>
        <h1>CustomVPNClient</h1>
      </header>
      {!link.up && (
        <div className="banner warn" role="status">
          <span>
            {link.reason === "INSUFFICIENT_RIGHTS"
              ? "This account may not control the VPN service."
              : "The VPN service is not running."}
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
      <Status status={status} profiles={profiles} error={error} onDismissError={() => setError(undefined)} />
      {link.up && <Profiles profiles={profiles} status={status} onChanged={refresh} />}
      {link.up && profiles.length > 0 && <Policy profiles={profiles} status={status} onProfilesChanged={refresh} />}
      {link.up && <Settings />}
    </main>
  );
}
