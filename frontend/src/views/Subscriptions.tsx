import { useEffect, useState } from "react";
import { api, formatBytes, message, on, type Subscription } from "../api";
import { language, t } from "../i18n";

// Go's zero time ("0001-01-01T00:00:00Z") means never.
const when = (iso?: string) => (iso && !iso.startsWith("0001") ? new Date(iso).toLocaleString(language()) : "");
const focusId = (id: string) => requestAnimationFrame(() => document.getElementById(id)?.focus());

/** Subscriptions section of the Profiles screen (003 US11): add, refresh, delete, details. */
export function Subscriptions({ onChanged }: { onChanged: () => void }) {
  const [subs, setSubs] = useState<Subscription[]>([]);
  const [url, setUrl] = useState("");
  const [busy, setBusy] = useState<string>(); // "add" or the id being refreshed
  const [error, setError] = useState<string>();
  const [note, setNote] = useState<string>();
  const [deleting, setDeleting] = useState<string>();
  const [withProfiles, setWithProfiles] = useState(true);

  const load = () => api.subscriptions().then(setSubs, (e) => setError(message(e)));
  useEffect(() => {
    void load();
    // The service refreshes on its own schedule too.
    return on("subscription.updated", () => {
      void load();
      onChanged();
    });
  }, []);

  const run = async (what: string, action: () => Promise<string | undefined>) => {
    setError(undefined);
    setNote(undefined);
    setBusy(what);
    try {
      setNote(await action());
      return true;
    } catch (e) {
      setError(message(e));
      return false;
    } finally {
      setBusy(undefined);
      void load();
      onChanged();
    }
  };

  const details = (s: Subscription) => {
    const used = formatBytes(s.usage.upload + s.usage.download);
    const parts = [t("subs.profiles", { n: s.profileIds?.length ?? 0 })];
    if (s.usage.total > 0) parts.push(t("subs.used", { used, total: formatBytes(s.usage.total) }));
    else if (s.usage.upload + s.usage.download > 0) parts.push(t("subs.usedOnly", { used }));
    if (s.usage.expire) parts.push(t("subs.expires", { date: new Date(s.usage.expire * 1000).toLocaleDateString(language()) }));
    parts.push(when(s.lastFetch) ? t("subs.updated", { time: when(s.lastFetch) }) : t("subs.never"));
    return parts.join(" · ");
  };

  return (
    <section className="import-sheet subs" aria-labelledby="subs-title">
      <h2 id="subs-title">{t("subs.title")}</h2>
      <p className="muted">{t("subs.hint")}</p>
      {error && (
        <div className="banner error" role="alert">
          <span>{error}</span>
          <button className="link" onClick={() => setError(undefined)}>
            {t("common.dismiss")}
          </button>
        </div>
      )}
      {note && (
        <p className="screen-note" role="status">
          {note}
        </p>
      )}
      {subs.length > 0 && (
        <ul className="subs-list">
          {subs.map((s) => (
            <li key={s.id} className="sub-row">
              <div className="sub-main">
                <span className="sub-title">{s.title}</span>
                <span className="muted">{details(s)}</span>
                {s.lastError && <span className="warn-text">{t("subs.failed", { error: s.lastError })}</span>}
                {!!s.rejected?.length && (
                  <details className="sub-rejected">
                    <summary>{t("subs.rejected", { n: s.rejected.length })}</summary>
                    <ul>
                      {s.rejected.map((r, i) => (
                        <li key={i}>
                          <b>{r.name}</b>: {r.reason}
                        </li>
                      ))}
                    </ul>
                  </details>
                )}
              </div>
              <div className="sub-act">
                <button
                  className="link"
                  aria-label={t("subs.refreshName", { name: s.title })}
                  disabled={!!busy}
                  onClick={() => void run(s.id, async () => (await api.refreshSubscription(s.id), undefined))}
                >
                  {busy === s.id ? t("subs.refreshing") : t("subs.refresh")}
                </button>
                <button
                  id={`sub-delete-${s.id}`}
                  className="link"
                  aria-label={t("subs.deleteName", { name: s.title })}
                  onClick={() => {
                    setWithProfiles(true);
                    setDeleting(s.id);
                  }}
                >
                  {t("subs.delete")}
                </button>
              </div>
              {deleting === s.id && (
                <div
                  className="row-confirm"
                  role="alert"
                  onKeyDown={(e) => {
                    if (e.key !== "Escape") return;
                    setDeleting(undefined);
                    focusId(`sub-delete-${s.id}`);
                  }}
                >
                  <span>{t("subs.confirmDelete", { name: s.title })}</span>
                  <label className="sub-with-profiles">
                    <input type="checkbox" checked={withProfiles} onChange={(e) => setWithProfiles(e.target.checked)} />
                    {t("subs.deleteProfiles")}
                  </label>
                  <button
                    onClick={() =>
                      void run("delete", async () => (await api.deleteSubscription(s.id, withProfiles), t("subs.deleted", { name: s.title }))).then((ok) => {
                        setDeleting(undefined);
                        focusId(ok ? "subs-title" : `sub-delete-${s.id}`);
                      })
                    }
                  >
                    {t("subs.deleteSub")}
                  </button>
                  <button
                    className="link"
                    autoFocus
                    onClick={() => {
                      setDeleting(undefined);
                      focusId(`sub-delete-${s.id}`);
                    }}
                  >
                    {t("common.cancel")}
                  </button>
                </div>
              )}
            </li>
          ))}
        </ul>
      )}
      <form
        className="import-actions sub-add"
        onSubmit={(e) => {
          e.preventDefault();
          void run("add", async () => {
            const s = await api.addSubscription(url.trim());
            setUrl("");
            return t("subs.added", { name: s.title, n: s.profileIds?.length ?? 0 });
          });
        }}
      >
        <input type="url" aria-label={t("subs.url")} placeholder="https://" value={url} onChange={(e) => setUrl(e.target.value)} />
        <button type="submit" className="secondary" disabled={!url.trim() || !!busy}>
          {busy === "add" ? t("subs.adding") : t("subs.add")}
        </button>
      </form>
    </section>
  );
}
