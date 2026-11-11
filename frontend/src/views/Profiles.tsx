import { useRef, useState } from "react";
import { api, message, type Profile, type Status } from "../api";

interface Props {
  profiles: Profile[];
  status: Status;
  onChanged: () => void;
}

export function Profiles({ profiles, status, onChanged }: Props) {
  const [paste, setPaste] = useState("");
  const [error, setError] = useState<string>();
  const [editing, setEditing] = useState<string>();
  const [name, setName] = useState("");
  const fileInput = useRef<HTMLInputElement>(null);
  const busy = status.state === "Connecting" || status.state === "Reconnecting";

  const run = async (action: () => Promise<unknown>) => {
    setError(undefined);
    try {
      await action();
      onChanged();
    } catch (e) {
      setError(message(e));
    }
  };

  const importFile = async (file: File) => {
    if (file.size > 1024 * 1024) {
      setError("The file is larger than 1 MiB.");
      return;
    }
    await run(async () => api.importProfile(await file.text(), file.name));
  };

  return (
    <section className="profiles">
      <h2>Profiles</h2>
      {profiles.length === 0 && <p className="muted">No profiles yet. Import an AmneziaWG or OpenVPN configuration below.</p>}
      <ul>
        {profiles.map((p) => {
          const current = status.profileId === p.id && status.state !== "Disconnected";
          return (
            <li key={p.id} className={current ? "current" : undefined}>
              {editing === p.id ? (
                <form
                  className="rename"
                  onSubmit={(e) => {
                    e.preventDefault();
                    void run(() => api.updateProfile(p.id, name, p.killSwitch)).then(() => setEditing(undefined));
                  }}
                >
                  <input aria-label="Profile name" value={name} maxLength={64} onChange={(e) => setName(e.target.value)} autoFocus />
                  <button type="submit">Save</button>
                  <button type="button" className="link" onClick={() => setEditing(undefined)}>
                    Cancel
                  </button>
                </form>
              ) : (
                <div className="name">
                  <strong>{p.name}</strong>
                  <span className="tag">{p.protocol === "amneziawg" ? "AmneziaWG" : "OpenVPN"}</span>
                </div>
              )}
              <label className="toggle" title="Block all traffic if the VPN drops">
                <input type="checkbox" checked={p.killSwitch} onChange={(e) => void run(() => api.updateProfile(p.id, p.name, e.target.checked))} />
                Kill switch
              </label>
              <div className="actions">
                <button onClick={() => void run(() => api.connect(p.id))} disabled={busy || (current && status.state === "Connected")}>
                  Connect
                </button>
                <button
                  className="link"
                  onClick={() => {
                    setEditing(p.id);
                    setName(p.name);
                  }}
                >
                  Rename
                </button>
                <button
                  className="link danger"
                  disabled={current}
                  onClick={() => {
                    if (confirm(`Delete "${p.name}"? Its keys and passwords are removed too.`)) void run(() => api.deleteProfile(p.id));
                  }}
                >
                  Delete
                </button>
              </div>
            </li>
          );
        })}
      </ul>

      <h3>Import</h3>
      <div className="import">
        <button onClick={() => fileInput.current?.click()}>Choose file…</button>
        <input
          ref={fileInput}
          type="file"
          accept=".conf,.ovpn,.vpn,.txt"
          hidden
          onChange={(e) => {
            const f = e.target.files?.[0];
            e.target.value = "";
            if (f) void importFile(f);
          }}
        />
        <span className="muted">.conf, .ovpn, or Amnezia .vpn</span>
      </div>
      <form
        className="paste"
        onSubmit={(e) => {
          e.preventDefault();
          void run(() => api.importProfile(paste.trim(), "")).then(() => setPaste(""));
        }}
      >
        <textarea aria-label="Paste a vpn:// link or config" placeholder="…or paste a vpn:// link or a whole config" value={paste} onChange={(e) => setPaste(e.target.value)} rows={3} />
        <button type="submit" disabled={!paste.trim()}>
          Import pasted
        </button>
      </form>
      {error && (
        <div className="banner error" role="alert">
          <span>{error}</span>
          <button className="link" onClick={() => setError(undefined)}>
            Dismiss
          </button>
        </div>
      )}
    </section>
  );
}
