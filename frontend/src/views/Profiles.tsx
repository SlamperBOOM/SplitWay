import { useEffect, useRef, useState } from "react";
import { api, message, on, protocolLabel, type Latency, type Policy, type Profile, type RuleList, type Status } from "../api";
import { t } from "../i18n";
import { Subscriptions } from "./Subscriptions";

interface Props {
  profiles: Profile[];
  status: Status;
  visible: boolean;
  onChanged: () => void;
}

// Inline forms and confirms hand focus back to a control that is still on the page once they close.
const focusId = (id: string) => requestAnimationFrame(() => document.getElementById(id)?.focus());

export function Profiles({ profiles, status, visible, onChanged }: Props) {
  const [paste, setPaste] = useState("");
  const [error, setError] = useState<string>();
  const [note, setNote] = useState<string>();
  const [editing, setEditing] = useState<string>();
  const [deleting, setDeleting] = useState<string>();
  const [name, setName] = useState("");
  const [policies, setPolicies] = useState<Record<string, Policy>>({});
  const [lists, setLists] = useState<Record<string, RuleList>>({});
  const [latency, setLatency] = useState<Record<string, Latency>>({});
  const [measuring, setMeasuring] = useState(false);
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
    if (ok && imported) setNote(t("profiles.imported", { name: imported.name }));
    return ok;
  };

  // QR picture or clipboard import; an empty id means the user cancelled the file dialog.
  const importFrom = async (fn: () => Promise<Profile>) => {
    let imported: Profile | undefined;
    const ok = await run(async () => {
      imported = await fn();
    });
    if (ok && imported?.id) setNote(t("profiles.imported", { name: imported.name }));
  };

  // Ctrl+V outside a text field pastes a QR picture, or else a profile copied as text (US4).
  useEffect(() => {
    if (!visible) return;
    const onKey = (e: globalThis.KeyboardEvent) => {
      const el = e.target as HTMLElement;
      if (!(e.ctrlKey && e.key.toLowerCase() === "v") || el.closest("input, textarea, select, [contenteditable]")) return;
      e.preventDefault();
      void importFrom(async () => {
        try {
          return await api.pasteQR();
        } catch (err) {
          if (/^NO_PICTURE/.test(err instanceof Error ? err.message : String(err))) return api.importClipboard();
          throw err;
        }
      });
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  });

  const importFile = async (file: File) => {
    if (file.size > 1024 * 1024) {
      setError(t("profiles.tooLarge"));
      return;
    }
    await importText(await file.text(), file.name);
  };

  // Latency (US8): measured only on click; results stay until the next check.
  const measure = async () => {
    setMeasuring(true);
    setError(undefined);
    try {
      setLatency(await api.latency());
    } catch (e) {
      setError(message(e));
    } finally {
      setMeasuring(false);
    }
  };
  const latencyText = (p: Profile) => {
    const l = latency[p.id];
    if (!l) return undefined;
    if (l.noAnswer) return t("profiles.noAnswer");
    return t(l.via === "icmp" ? "profiles.pingMs" : "profiles.ms", { n: l.rttMs });
  };

  const rulesOf = (p: Profile) => {
    const pol = policies[p.policyId];
    if (!pol) return undefined;
    const list = lists[pol.mode === "whitelist" ? pol.whitelistListId : pol.blacklistListId];
    const count = list ? `${t("count.rules", { n: list.rules.length })} · ${list.name}` : "";
    return { mode: t(`mode.${pol.mode}`), detail: pol.mode === "off" ? t("profiles.everythingVpn") : count, policy: pol.name };
  };

  return (
    <div className="screen profiles-screen">
      <div className="screen-head">
        <div className="screen-title">
          <h1 id="profiles-title" tabIndex={-1}>
            {t("tab.profiles")}
          </h1>
          <p className="muted">
            {t("profiles.count", { n: profiles.length })} · {t("profiles.oneAtATime")}
          </p>
        </div>
        {profiles.length > 0 && (
          <div className="head-actions">
            <button className="secondary" onClick={() => void measure()} disabled={measuring}>
              {measuring ? t("profiles.measuring") : t("profiles.checkLatency")}
            </button>
          </div>
        )}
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
            {t("common.dismiss")}
          </button>
        </div>
      )}

      {profiles.length === 0 ? (
        <div className="profiles-empty">
          <h2>{t("common.noProfiles")}</h2>
          <p className="muted">{t("profiles.emptyText")}</p>
        </div>
      ) : (
        <ul className="profile-list">
          {profiles.map((p) => {
            const running = status.profileId === p.id && (s === "Connecting" || s === "Connected" || s === "Reconnecting");
            const lamp = !running ? "off" : s === "Connected" ? "go" : s === "Reconnecting" && p.killSwitch ? "blocked" : "wait";
            const rules = rulesOf(p);
            const where = [protocolLabel(p), latencyText(p), p.server].filter(Boolean).join(" · ");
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
                      <input aria-label={t("profiles.newName", { name: p.name })} value={name} maxLength={64} onChange={(e) => setName(e.target.value)} autoFocus />
                      <button type="submit" disabled={!name.trim()}>
                        {t("common.save")}
                      </button>
                      <button
                        type="button"
                        className="link"
                        onClick={() => {
                          setEditing(undefined);
                          focusId(`rename-${p.id}`);
                        }}
                      >
                        {t("common.cancel")}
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
                  <div className="p-rules" title={rules && t("profiles.policyTitle", { name: rules.policy })}>
                    {rules ? (
                      <>
                        <span>{rules.mode}</span>
                        <span className="p-sub">{rules.detail}</span>
                      </>
                    ) : (
                      <span className="p-sub">—</span>
                    )}
                    {profiles.length > 1 && (
                      <label className="p-backup" title={t("profiles.backupTitle")}>
                        {t("profiles.backup")}
                        <select
                          aria-label={t("profiles.backupFor", { name: p.name })}
                          value={p.failoverProfileId ?? ""}
                          onChange={(e) => void run(() => api.setFailover(p.id, e.target.value))}
                        >
                          <option value="">{t("profiles.backupNone")}</option>
                          {profiles
                            .filter((o) => o.id !== p.id)
                            .map((o) => (
                              <option key={o.id} value={o.id}>
                                {o.name}
                              </option>
                            ))}
                        </select>
                      </label>
                    )}
                  </div>
                )}
                <label className="switch-line" title={t("profiles.ksTitle")}>
                  <input
                    type="checkbox"
                    role="switch"
                    className="switch"
                    aria-label={t("profiles.ksFor", { name: p.name })}
                    checked={p.killSwitch}
                    onChange={(e) => void run(() => api.updateProfile(p.id, p.name, e.target.checked))}
                  />
                  {t("status.killSwitch")}
                </label>
                <div className="p-act">
                  {running ? (
                    <span className={`p-state lamp-text-${lamp}`}>{t(`state.${s}`)}</span>
                  ) : (
                    <button className="secondary" aria-label={t("profiles.connectName", { name: p.name })} onClick={() => void run(() => api.connect(p.id))} disabled={busy}>
                      {t("common.connect")}
                    </button>
                  )}
                  <button
                    id={`rename-${p.id}`}
                    className="link"
                    aria-label={t("profiles.renameName", { name: p.name })}
                    onClick={() => {
                      setDeleting(undefined);
                      setEditing(p.id);
                      setName(p.name);
                    }}
                  >
                    {t("profiles.rename")}
                  </button>
                  <button
                    id={`delete-${p.id}`}
                    className="link"
                    aria-label={t("profiles.deleteName", { name: p.name })}
                    disabled={running}
                    title={running ? t("profiles.disconnectFirst") : undefined}
                    onClick={() => {
                      setEditing(undefined);
                      setDeleting(p.id);
                    }}
                  >
                    {t("profiles.delete")}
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
                    <span>{t("profiles.confirmDelete", { name: p.name })}</span>
                    <button
                      onClick={() =>
                        void run(() => api.deleteProfile(p.id), t("profiles.deleted", { name: p.name })).then((ok) => {
                          setDeleting(undefined);
                          // The row is gone after a delete, so focus goes to the screen's heading.
                          focusId(ok ? "profiles-title" : `delete-${p.id}`);
                        })
                      }
                    >
                      {t("profiles.deleteProfile")}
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
                      {t("common.cancel")}
                    </button>
                  </div>
                )}
              </li>
            );
          })}
        </ul>
      )}

      <section className="import-sheet" aria-labelledby="import-title">
        <h2 id="import-title">{t("profiles.importTitle")}</h2>
        <div className="import-grid">
          <div className="import-file">
            <button onClick={() => fileInput.current?.click()}>{t("profiles.chooseFile")}</button>
            <p className="muted">{t("profiles.fileHint")}</p>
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
            <div className="import-actions">
              <button className="secondary" onClick={() => void importFrom(api.importQR)}>
                {t("profiles.fromQR")}
              </button>
              <button className="secondary" onClick={() => void importFrom(api.pasteQR)}>
                {t("profiles.pasteQR")}
              </button>
            </div>
            <p className="muted">{t("profiles.qrHint")}</p>
          </div>
          <form
            className="import-paste"
            onSubmit={(e) => {
              e.preventDefault();
              void importText(paste.trim(), "").then((ok) => ok && setPaste(""));
            }}
          >
            <textarea aria-label={t("profiles.pasteLabel")} placeholder={t("profiles.pastePlaceholder")} value={paste} onChange={(e) => setPaste(e.target.value)} rows={3} />
            <div className="import-actions">
              <button type="submit" className="secondary" disabled={!paste.trim()}>
                {t("profiles.importPasted")}
              </button>
              <button type="button" className="secondary" onClick={() => void importFrom(api.importClipboard)}>
                {t("profiles.fromClipboard")}
              </button>
            </div>
          </form>
        </div>
      </section>

      <Subscriptions onChanged={onChanged} />
    </div>
  );
}
