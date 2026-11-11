import { useEffect, useState } from "react";
import { api, formatBytes, message, type Profile, type Status as SessionStatus } from "../api";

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

  useEffect(() => setBusy(false), [status.state]);

  const disconnect = async () => {
    setBusy(true);
    setActionError(undefined);
    try {
      await api.disconnect();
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
            Disconnect
          </button>
        )}
      </div>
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
