import { useEffect, useRef, useState } from "react";
import { api, message, on, type Policy, type Profile, type RuleList, type Status } from "../api";

interface Props {
  profiles: Profile[];
  status: Status;
  visible: boolean;
  onChanged: () => void;
}

const protocolLabel = (p: Profile) => (p.protocol === "amneziawg" ? "AmneziaWG" : "OpenVPN");
const modeLabel = { off: "Off (no split)", blacklist: "Blacklist", whitelist: "Whitelist" };
// Inline forms and confirms hand focus back to a control that is still on the page once they close.
const focusId = (id: string) => requestAnimationFrame(() => document.getElementById(id)?.focus());

const stateWord = { Connecting: "Connecting…", Connected: "Connected", Reconnecting: "Reconnecting…" } as const;

export function Profiles({ profiles, status, visible, onChanged }: Props) {
  const [paste, setPaste] = useState("");
  const [error, setError] = useState<string>();
  const [note, setNote] = useState<string>();
  const [editing, setEditing] = useState<string>();
  const [deleting, setDeleting] = useState<string>();
  const [name, setName] = useState("");
  const [policies, setPolicies] = useState<Record<string, Policy>>({});
  const [lists, setLists] = useState<Record<string, RuleList>>({});
  const fileInput = useRef<HTMLInputElement>(null);
  const s = status.state;
  const busy = s === "Connecting" || s === "Reconnecting";

  // Each row names the rules its profile follows: the policy's mode and the list that mode uses.
  useEffect(() => {
    if (!visible) return;
    let live = true;
    const load = async () => {
      try {
        const ps = await api.listPolicies();
        const ids = [...new Set(ps.map((p) => (p.mode === "whitelist" ? p.whitelistListId : p.blacklistListId)))];
        const ls = await Promise.all(ids.map((id) => api.getRuleList(id).catch(() => undefined)));
        if (!live) return;
        setPolicies(Object.fromEntries(ps.map((p) => [p.id, p])));
        setLists(Object.fromEntries(ls.filter((l): l is RuleList => !!l).map((l) => [l.id, l])));
      } catch {
        /* the rules column stays empty; the Rules tab reports policy errors */
      }
    };
    void load();
    const off = on("policy.applied", () => void load());
    return () => {
      live = false;
      off();
    };
  }, [visible, profiles]);

  const run = async (action: () => Promise<unknown>, done?: string) => {
    setError(undefined);
    setNote(undefined);
    try {
      await action();
      if (done) setNote(done);
      onChanged();
      return true;
    } catch (e) {
      setError(message(e));
      return false;
    }
  };

  const importText = async (content: string, source: string) => {
    let imported: Profile | undefined;
    const ok = await run(async () => {
      imported = await api.importProfile(content, source);
    });
    if (ok && imported) setNote(`Imported “${imported.name}”.`);
    return ok;
  };

  const importFile = async (file: File) => {
    if (file.size > 1024 * 1024) {
      setError("The file is larger than 1 MiB.");
      return;
    }
    await importText(await file.text(), file.name);
  };

  const rulesOf = (p: Profile) => {
    const pol = policies[p.policyId];
    if (!pol) return undefined;
    const list = lists[pol.mode === "whitelist" ? pol.whitelistListId : pol.blacklistListId];
    const count = list ? `${list.rules.length} ${list.rules.length === 1 ? "rule" : "rules"} · ${list.name}` : "";
    return { mode: modeLabel[pol.mode], detail: pol.mode === "off" ? "Everything through the VPN" : count, policy: pol.name };
  };

  return (
    <div className="screen profiles-screen">
      <div className="screen-head">
        <div className="screen-title">
          <h1 id="profiles-title" tabIndex={-1}>
            Profiles
          </h1>
          <p className="muted">{profiles.length === 1 ? "1 profile" : `${profiles.length} profiles`} · one connects at a time</p>
        </div>
      </div>

      {note && (
        <p className="screen-note" role="status">
          {note}
        </p>
      )}
      {error && (
        <div className="banner error" role="alert">
          <span>{error}</span>
          <button className="link" onClick={() => setError(undefined)}>
            Dismiss
          </button>
        </div>
      )}

      {profiles.length === 0 ? (
        <div className="profiles-empty">
          <h2>No profiles yet</h2>
          <p className="muted">Import a configuration from your server below: an AmneziaWG or WireGuard .conf, an OpenVPN .ovpn, or an Amnezia vpn:// link.</p>
        </div>
      ) : (
        <ul className="profile-list">
          {profiles.map((p) => {
            const running = status.profileId === p.id && (s === "Connecting" || s === "Connected" || s === "Reconnecting");
            const lamp = !running ? "off" : s === "Connected" ? "go" : s === "Reconnecting" && p.killSwitch ? "blocked" : "wait";
            const rules = rulesOf(p);
            const where = [protocolLabel(p), p.server].filter(Boolean).join(" · ");
            return (
              <li key={p.id} className={["profile", running && "running", editing === p.id && "editing"].filter(Boolean).join(" ")}>
                <span className={`lamp lamp-${lamp}`} aria-hidden="true" />
                <div className="p-id">
                  {editing === p.id ? (
                    <form
                      className="rename"
                      onSubmit={(e) => {
                        e.preventDefault();
                        void run(() => api.updateProfile(p.id, name.trim(), p.killSwitch)).then((ok) => {
                          if (!ok) return;
                          setEditing(undefined);
                          focusId(`rename-${p.id}`);
                        });
                      }}
                      onKeyDown={(e) => {
                        if (e.key !== "Escape") return;
                        setEditing(undefined);
                        focusId(`rename-${p.id}`);
                      }}
                    >
                      <input aria-label={`New name for ${p.name}`} value={name} maxLength={64} onChange={(e) => setName(e.target.value)} autoFocus />
                      <button type="submit" disabled={!name.trim()}>
                        Save
                      </button>
                      <button
                        type="button"
                        className="link"
                        onClick={() => {
                          setEditing(undefined);
                          focusId(`rename-${p.id}`);
                        }}
                      >
                        Cancel
                      </button>
                    </form>
                  ) : (
                    <>
                      <strong title={p.name}>{p.name}</strong>
                      <span className="p-sub" title={where}>
                        {where}
                      </span>
                    </>
                  )}
                </div>
                {editing !== p.id && (
                  <div className="p-rules" title={rules && `Policy “${rules.policy}”`}>
                    {rules ? (
                      <>
                        <span>{rules.mode}</span>
                        <span className="p-sub">{rules.detail}</span>
                      </>
                    ) : (
                      <span className="p-sub">—</span>
                    )}
                  </div>
                )}
                <label className="switch-line" title="Block traffic that should use the VPN while the VPN is down">
                  <input
                    type="checkbox"
                    role="switch"
                    className="switch"
                    aria-label={`Kill switch for ${p.name}`}
                    checked={p.killSwitch}
                    onChange={(e) => void run(() => api.updateProfile(p.id, p.name, e.target.checked))}
                  />
                  Kill switch
                </label>
                <div className="p-act">
                  {running ? (
                    <span className={`p-state lamp-text-${lamp}`}>{stateWord[s as keyof typeof stateWord]}</span>
                  ) : (
                    <button className="secondary" aria-label={`Connect ${p.name}`} onClick={() => void run(() => api.connect(p.id))} disabled={busy}>
                      Connect
                    </button>
                  )}
                  <button
                    id={`rename-${p.id}`}
                    className="link"
                    aria-label={`Rename ${p.name}`}
                    onClick={() => {
                      setDeleting(undefined);
                      setEditing(p.id);
                      setName(p.name);
                    }}
                  >
                    Rename
                  </button>
                  <button
                    id={`delete-${p.id}`}
                    className="link"
                    aria-label={`Delete ${p.name}`}
                    disabled={running}
                    title={running ? "Disconnect before deleting this profile" : undefined}
                    onClick={() => {
                      setEditing(undefined);
                      setDeleting(p.id);
                    }}
                  >
                    Delete
                  </button>
                </div>
                {deleting === p.id && (
                  <div
                    className="row-confirm"
                    role="alert"
                    onKeyDown={(e) => {
                      if (e.key !== "Escape") return;
                      setDeleting(undefined);
                      focusId(`delete-${p.id}`);
                    }}
                  >
                    <span>
                      Delete “{p.name}”? Its keys and passwords are removed too. This cannot be undone.
                    </span>
                    <button
                      onClick={() =>
                        void run(() => api.deleteProfile(p.id), `Deleted “${p.name}”.`).then((ok) => {
                          setDeleting(undefined);
                          // The row is gone after a delete, so focus goes to the screen's heading.
                          focusId(ok ? "profiles-title" : `delete-${p.id}`);
                        })
                      }
                    >
                      Delete profile
                    </button>
                    {/* Focus starts on the safe choice. */}
                    <button
                      className="link"
                      autoFocus
                      onClick={() => {
                        setDeleting(undefined);
                        focusId(`delete-${p.id}`);
                      }}
                    >
                      Cancel
                    </button>
                  </div>
                )}
              </li>
            );
          })}
        </ul>
      )}

      <section className="import-sheet" aria-labelledby="import-title">
        <h2 id="import-title">Import a profile</h2>
        <div className="import-grid">
          <div className="import-file">
            <button onClick={() => fileInput.current?.click()}>Choose file…</button>
            <p className="muted">AmneziaWG or WireGuard .conf, OpenVPN .ovpn, Amnezia .vpn. Up to 1 MiB.</p>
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
          </div>
          <form
            className="import-paste"
            onSubmit={(e) => {
              e.preventDefault();
              void importText(paste.trim(), "").then((ok) => ok && setPaste(""));
            }}
          >
            <textarea aria-label="Paste a vpn:// link or a whole config" placeholder="…or paste a vpn:// link or a whole config" value={paste} onChange={(e) => setPaste(e.target.value)} rows={3} />
            <button type="submit" className="secondary" disabled={!paste.trim()}>
              Import pasted
            </button>
          </form>
        </div>
      </section>
    </div>
  );
}
