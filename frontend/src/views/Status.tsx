import { useEffect, useState } from "react";
import { api, formatBytes, message, on, type ErrorInfo, type Profile, type Status as SessionStatus } from "../api";

const labels: Record<SessionStatus["state"], string> = {
  Disconnected: "Disconnected",
  Connecting: "Connecting…",
  Connected: "Connected",
  Reconnecting: "Reconnecting…",
  Failed: "Failed",
};

interface Props {
  status: SessionStatus;
  profiles: Profile[];
  error?: string;
  onDismissError: () => void;
}

export function Status({ status, profiles, error, onDismissError }: Props) {
  const [busy, setBusy] = useState(false);
  const [actionError, setActionError] = useState<string>();
  const profile = profiles.find((p) => p.id === status.profileId);
  const active = status.state !== "Disconnected" && status.state !== "Failed";
  const shown = actionError ?? error;

  const [warning, setWarning] = useState<string>();

  useEffect(() => setBusy(false), [status.state]);
  useEffect(() => on<ErrorInfo>("warning", (w) => setWarning(w.message)), []);

  const reconnecting = status.state === "Reconnecting";

  const disconnect = async () => {
    setBusy(true);
    setActionError(undefined);
    try {
      await (reconnecting ? api.cancelReconnect() : api.disconnect());
    } catch (e) {
      setActionError(message(e));
      setBusy(false);
    }
  };

  return (
    <section className="status" aria-live="polite">
      <div className={`state state-${status.state.toLowerCase()}`}>
        <span className="dot" aria-hidden="true" />
        <div>
          <h2>{labels[status.state]}</h2>
          <p className="muted">{profile ? `${profile.name} · ${profile.protocol === "amneziawg" ? "AmneziaWG" : "OpenVPN"}` : "No active profile"}</p>
        </div>
        {active && (
          <button className="secondary" onClick={disconnect} disabled={busy}>
            {reconnecting ? "Stop reconnecting" : "Disconnect"}
          </button>
        )}
      </div>
      {reconnecting && (
        <div className="banner warn" role="status">
          <span>
            Attempt {status.attempt}
            {status.lastError ? `: ${status.lastError.message}` : ""}.{" "}
            {profile?.killSwitch
              ? "Kill switch is on: internet access stays blocked until the VPN is back."
              : "Kill switch is off: traffic goes around the VPN until it is back."}
          </span>
        </div>
      )}
      {status.state === "Connected" && (
        <dl className="traffic">
          <div>
            <dt>Received</dt>
            <dd>{formatBytes(status.bytesDown)}</dd>
          </div>
          <div>
            <dt>Sent</dt>
            <dd>{formatBytes(status.bytesUp)}</dd>
          </div>
        </dl>
      )}
      {warning && (
        <div className="banner warn" role="status">
          <span>{warning}</span>
          <button className="link" onClick={() => setWarning(undefined)}>
            Dismiss
          </button>
        </div>
      )}
      {shown && (
        <div className="banner error" role="alert">
          <span>{shown}</span>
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
    </section>
  );
}
