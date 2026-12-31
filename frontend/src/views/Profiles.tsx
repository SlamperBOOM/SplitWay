import { Fragment, useEffect, useRef, useState } from "react";
import { api, editsLocked, formatBytes, linux, message, on, protocolLabel, type Latency, type Policy, type Profile, type ShareAction, type ShareStatus, type Status, type Subscription } from "../api";
import { errorText, language, t } from "../i18n";
import { ProfileFile } from "./Archive";
import { AddProfile } from "./AddProfile";
import { Menu } from "./Menu";
import { ShareReview, type PendingShare } from "./ShareReview";

type ShareSelection =
  | { scope: "subscription"; subscription: Subscription }
  | { scope: "profile"; subscription: Subscription; profile: Profile };

interface Props {
  onRestore: () => void;
  profiles: Profile[];
  status: Status;
  visible: boolean;
  onChanged: () => void;
  expand?: string; // a profile to open, from a link on Rules
  onExpanded: () => void;
  add?: "requested" | "open";
  setAdding: (open: boolean) => void;
}

// Inline forms and confirms hand focus back to a control that is still on the page once they close.
const focusId = (id: string) => requestAnimationFrame(() => document.getElementById(id)?.focus());
// Go's zero time ("0001-01-01T00:00:00Z") means never.
const when = (iso?: string) => (iso && !iso.startsWith("0001") ? new Date(iso).toLocaleString(language()) : "");

const chevron = (
  <svg className="chev" viewBox="0 0 16 16" aria-hidden="true">
    <path d="M6 3.5 10.5 8 6 12.5" />
  </svg>
);

export function Profiles({ onRestore, profiles, status, visible, onChanged, expand, onExpanded, add, setAdding }: Props) {
  const [error, setError] = useState<string>();
  const [fileProfile, setFileProfile] = useState<Profile>();
  const [note, setNote] = useState<string>();
  const [open, setOpen] = useState<string>();
  const [rowNote, setRowNote] = useState<string>(); // the open strip's status line
  const [editing, setEditing] = useState<string>();
  const [deleting, setDeleting] = useState<string>();
  const [name, setName] = useState("");
  const [policies, setPolicies] = useState<Policy[]>([]);
  const [subs, setSubs] = useState<Subscription[]>([]);
  const [sharing, setSharing] = useState(false);
  const [review, setReview] = useState<PendingShare>();
  const shareRequest = useRef(0);
  const [subBusy, setSubBusy] = useState<string>();
  const [reviewTLS, setReviewTLS] = useState<string>();
  const [subDeleting, setSubDeleting] = useState<string>();
  const [withProfiles, setWithProfiles] = useState(true);
  const [latency, setLatency] = useState<Record<string, Latency>>({});
  const [measuring, setMeasuring] = useState(false);
  const adding = add === "open";
  const addButton = useRef<HTMLButtonElement>(null);
  const [fresh, setFresh] = useState<string>(); // a just-imported profile, highlighted briefly
  const s = status.state;
  const locked = editsLocked(status);

  const loadSubs = () => api.subscriptions().then(setSubs, (e) => setError(message(e)));
  useEffect(() => {
    void loadSubs();
    // The service refreshes on its own schedule too.
    return on("subscription.updated", () => {
      void loadSubs();
      onChanged();
    });
  }, []);
  useEffect(() => {
    if (visible) void api.listPolicies().then(setPolicies, () => undefined);
  }, [visible, profiles]);

  // Give AddProfile the same opener as a click in the header, after the guide closes.
  useEffect(() => {
    if (!visible || add !== "requested") return;
    addButton.current?.focus();
    setAdding(true);
  }, [visible, add, setAdding]);

  // A link on Rules opens that profile's strip.
  useEffect(() => {
    if (!expand || !visible) return;
    setOpen(expand);
    setRowNote(undefined);
    onExpanded();
    requestAnimationFrame(() => {
      const row = document.getElementById(`row-${expand}`);
      row?.scrollIntoView({ block: "nearest" });
      row?.focus();
    });
  }, [expand, visible]);

  useEffect(() => {
    if (!fresh) return;
    requestAnimationFrame(() => document.getElementById(`row-${fresh}`)?.scrollIntoView({ block: "nearest" }));
    const timer = setTimeout(() => setFresh(undefined), 2400);
    return () => clearTimeout(timer);
  }, [fresh]);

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

  const imported = (p: Profile, text: string) => {
    setAdding(false);
    setNote(text);
    setFresh(p.id);
    onChanged();
  };

  // Ctrl+V outside a text field imports a profile copied as text (US4).
  useEffect(() => {
    if (!visible || adding) return;
    const onKey = (e: globalThis.KeyboardEvent) => {
      const el = e.target as HTMLElement;
      if (!(e.ctrlKey && e.key.toLowerCase() === "v") || el.closest('input, textarea, select, [contenteditable], [role="dialog"]')) return;
      e.preventDefault();
      void api.importClipboard().then(
        (p) => imported(p, t("profiles.imported", { name: p.name })),
        (err) => setError(message(err)),
      );
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  });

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
    if (!l) return "—";
    if (l.noAnswer) return t("profiles.noAnswer");
    return t(l.via === "icmp" ? "profiles.pingMs" : "profiles.ms", { n: l.rttMs });
  };

  const subRun = async (what: string, action: () => Promise<string | undefined>) => {
    setError(undefined);
    setNote(undefined);
    setSubBusy(what);
    try {
      setNote(await action());
      return true;
    } catch (e) {
      // Refresh failures already appear on the subscription row.
      if (!/^SUBSCRIPTION_[A-Z_]+:/.test(e instanceof Error ? e.message : String(e))) setError(message(e));
      return false;
    } finally {
      setSubBusy(undefined);
      void loadSubs();
      onChanged();
    }
  };

  const cancelShare = (id: string) => {
    setReview(undefined);
    // An unreachable helper cannot export. The unused preparation also expires.
    void api.cancelShare(id).catch(() => undefined);
  };

  // Don't present a late service reply after the user has left this screen.
  useEffect(() => {
    if (!visible || adding) {
      shareRequest.current++;
      if (review) cancelShare(review.id);
    }
  }, [visible, adding, review]);

  const shareResult = (result: ShareStatus) => {
    if (result === "shown") return;
    if (result === "copied" || result === "canceled") setNote(t(`share.${result}`));
    else setError(t(`share.${result}`));
  };

  const prepareShare = async (selection: ShareSelection, action: ShareAction) => {
    const request = ++shareRequest.current;
    setSharing(true);
    setError(undefined);
    setNote(undefined);
    try {
      const { scope, subscription } = selection;
      if (!subscription.id || (scope !== "subscription" && scope !== "profile")) return shareResult("failed");
      if (scope === "profile") {
        const { profile } = selection;
        if (!profile || !profile.id || !profile.id.trim() || !subscription.profileIds?.includes(profile.id)) {
          return shareResult("failed");
        }
      }
      const prepared = scope === "profile"
        ? await api.prepareShare(subscription.id, selection.profile.id, action, "profile")
        : await api.prepareShare(subscription.id, "", action, "subscription");
      if (request !== shareRequest.current) {
        if (prepared.status === "ready") cancelShare(prepared.id);
        return;
      }
      if (prepared.status !== "ready") return shareResult(prepared.status);
      if (prepared.scope !== scope || !prepared.id || !prepared.name?.trim()) {
        if (prepared.id) cancelShare(prepared.id);
        return shareResult("failed");
      }
      setReview({ id: prepared.id, name: prepared.name, profile: prepared.scope === "profile", action });
    } catch {
      shareResult("failed");
    } finally {
      setSharing(false);
    }
  };

  const confirmShare = async (id: string) => {
    setReview(undefined);
    setSharing(true);
    try {
      shareResult(await api.confirmShare(id));
    } catch {
      shareResult("failed");
    } finally {
      setSharing(false);
    }
  };

  const shareItems = (selection: ShareSelection) => {
    const disabled = sharing || !!review || !!subBusy;
    return [
      {
        label: t(selection.scope === "profile" ? "share.copyProfile" : "share.copySubscription"),
        disabled,
        onSelect: () => void prepareShare(selection, "copy"),
      },
      {
        label: t("share.showQR"),
        disabled,
        onSelect: () => void prepareShare(selection, "qr"),
      },
    ];
  };

  const expiryDate = (sub: Subscription) => {
    const seconds = sub.usage.expire ?? 0;
    const date = new Date(seconds * 1000);
    return seconds > 0 && Number.isFinite(date.getTime()) ? date.toLocaleDateString(language()) : "";
  };

  const subMeta = (sub: Subscription) => {
    const used = formatBytes(sub.usage.upload + sub.usage.download);
    const parts = [t("subs.kind")];
    if (sub.usage.total > 0) parts.push(t("subs.used", { used, total: formatBytes(sub.usage.total) }));
    else if (sub.usage.upload + sub.usage.download > 0) parts.push(t("subs.usedOnly", { used }));
    const date = expiryDate(sub);
    if (date) parts.push(t("subs.expires", { date }));
    return parts.join(" · ");
  };

  // A change to how a connected profile routes reconnects it (service rule); say so in the strip.
  const routeChange = async (p: Profile, action: () => Promise<unknown>) => {
    const connected = s === "Connected" && status.profileId === p.id;
    if (await run(action)) setRowNote(connected ? t("policy.reconnectApply") : undefined);
  };

  const fromSub = new Map<string, Subscription>();
  for (const sub of subs) for (const id of sub.profileIds ?? []) fromSub.set(id, sub);
  const manual = profiles.filter((p) => !fromSub.has(p.id));
  const grouped = subs.length > 0;

  const row = (p: Profile) => {
    const running = status.profileId === p.id && (s === "Connecting" || s === "Connected" || s === "Reconnecting");
    const lamp = !running ? "off" : s === "Connected" ? "go" : s === "Reconnecting" && p.killSwitch ? "blocked" : "wait";
    const isOpen = open === p.id;
    const sub = fromSub.get(p.id);
    const where = [protocolLabel(p), p.server].filter(Boolean).join(" · ");
    return (
      <li key={p.id} className={["profile", isOpen && "open", fresh === p.id && "fresh"].filter(Boolean).join(" ")}>
        <button
          id={`row-${p.id}`}
          type="button"
          className="prow"
          aria-expanded={isOpen}
          aria-controls={`detail-${p.id}`}
          onClick={() => {
            setOpen(isOpen ? undefined : p.id);
            setRowNote(undefined);
            setEditing(undefined);
            setDeleting(undefined);
          }}
        >
          <span className={`lamp lamp-${lamp}`} aria-hidden="true" />
          <span className="p-id">
            <strong title={p.name}>{p.name}</strong>
            <span className="p-sub" title={where}>
              {where}
            </span>
          </span>
          <span className="p-lat" data-result={measuring || !latency[p.id] ? undefined : latency[p.id].noAnswer ? "missing" : "reply"}>
            {measuring ? <progress aria-label={t("profiles.measuring")} /> : latencyText(p)}
          </span>
          <span className={`p-state lamp-text-${lamp}`}>{running ? t(`state.${s}`) : ""}</span>
          {chevron}
        </button>
        {isOpen && (
          <div className="pdetail" id={`detail-${p.id}`}>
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
                <button type="submit" disabled={locked || !name.trim()}>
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
              <div className="pd-line">
                <label>
                  {t("profiles.rules")}
                  <select disabled={locked} value={p.policyId} onChange={(e) => void routeChange(p, () => api.setProfilePolicy(p.id, e.target.value))}>
                    <option value="">{t("profiles.noPolicy")}</option>
                    {policies.map((pol) => (
                      <option key={pol.id} value={pol.id}>
                        {pol.name}
                      </option>
                    ))}
                  </select>
                </label>
                <label className="pd-ks" title={t("profiles.ksTitle")}>
                  <input
                    type="checkbox"
                    role="switch"
                    className="switch"
                    disabled={locked}
                    aria-describedby={linux ? `ks-${p.id}` : undefined}
                    checked={p.killSwitch}
                    onChange={(e) => {
                      const enabled = e.currentTarget.checked;
                      void routeChange(p, () => api.updateProfile(p.id, p.name, enabled));
                    }}
                  />
                  {t("status.killSwitch")}
                </label>
                {profiles.length > 1 && (
                  <label title={t("profiles.backupTitle")}>
                    {t("profiles.backup")}
                    <select value={p.failoverProfileId ?? ""} onChange={(e) => void run(() => api.setFailover(p.id, e.target.value))}>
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
                {sub && <span className="pd-from">{t("profiles.fromSub", { name: sub.title })}</span>}
              </div>
            )}
            {linux && editing !== p.id && <p className="plan-note" id={`ks-${p.id}`}>{t(p.killSwitch ? "linux.protected" : "linux.unprotected")}</p>}
            {/* The note has a fixed slot, so the controls never move when it comes or goes. */}
            <div className="pd-foot">
              <p className="pd-note grow" role="status">
                {rowNote ?? ""}
              </p>
              {editing !== p.id && (
                <>
                  {!linux && ["openvpn","amneziawg"].includes(p.protocol) && <button className="link" disabled={locked} onClick={()=>setFileProfile(p)}>{t("archive.profile")}</button>}
                  {sub && (
                    <Menu
                      label="···"
                      name={t("subs.moreName", { name: p.name })}
                      className="link more"
                      items={shareItems({ scope: "profile", subscription: sub, profile: p })}
                    />
                  )}
                  <button
                    id={`rename-${p.id}`}
                    disabled={locked}
                    type="button"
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
                    type="button"
                    className="link"
                    aria-label={t("profiles.deleteName", { name: p.name })}
                    disabled={locked || running}
                    title={running ? t("profiles.disconnectFirst") : undefined}
                    onClick={() => {
                      setEditing(undefined);
                      setDeleting(p.id);
                    }}
                  >
                    {t("profiles.delete")}
                  </button>
                </>
              )}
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
                  disabled={locked}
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
          </div>
        )}
      </li>
    );
  };

  const subHead = (sub: Subscription) => (
    <li className="ghead">
      <div className="ghead-line">
        <b id={`sub-${sub.id}`}>{sub.title}</b>
        {sub.lastError ? (
          <span className="meta sub-error">
            <span className="warn-text">
              {sub.tlsChange ? t("subs.tlsBlocked") : errorText(sub.lastErrorCode ?? "SUBSCRIPTION_FETCH_FAILED", sub.lastError)}
            </span>
            {expiryDate(sub) && <span>{t("subs.previousExpiry", { date: expiryDate(sub) })}</span>}
          </span>
        ) : (
          <span className="meta" title={when(sub.lastFetch) ? t("subs.updated", { time: when(sub.lastFetch) }) : t("subs.never")}>
            {subMeta(sub)}
          </span>
        )}
        <button
          type="button"
          className="link"
          aria-label={t("subs.refreshName", { name: sub.title })}
          disabled={!!subBusy}
          onClick={() => void subRun(sub.id, async () => (await api.refreshSubscription(sub.id), undefined))}
        >
          {subBusy === sub.id ? t("subs.refreshing") : t("subs.refresh")}
        </button>
        <Menu
          id={`sub-actions-${sub.id}`}
          label="···"
          name={t("subs.moreName", { name: sub.title })}
          className="link more"
          items={[
            ...shareItems({ scope: "subscription", subscription: sub }),
            {
              label: t("subs.deleteSub"),
              onSelect: () => {
                setWithProfiles(true);
                setSubDeleting(sub.id);
              },
            },
          ]}
        />
      </div>
      {sub.tlsChange && (
        <div className="row-confirm" role="alert">
          <span>{t("subs.tlsWarning", {
            names: profiles.filter((p) => sub.tlsChange?.profileIds.includes(p.id)).map((p) => p.name).join(", ") || sub.title,
          })}</span>
          {reviewTLS === sub.tlsChange.revision ? (
            <>
              <button type="button" className="link" disabled={!!subBusy} onClick={() => setReviewTLS(undefined)}>
                {t("common.cancel")}
              </button>
              <button type="button" disabled={!!subBusy} onClick={() => {
                const revision = sub.tlsChange?.revision;
                setReviewTLS(undefined);
                if (revision) void subRun(sub.id, async () => (await api.confirmSubscriptionTLS(sub.id, revision), undefined));
              }}>{t("subs.tlsConfirm")}</button>
            </>
          ) : (
            <button type="button" className="link" disabled={!!subBusy} onClick={() => setReviewTLS(sub.tlsChange?.revision)}>
              {t("subs.tlsReview")}
            </button>
          )}
        </div>
      )}
      {!!sub.rejected?.length && (
        <details className="sub-rejected">
          <summary>{t("subs.rejected", { n: sub.rejected.length })}</summary>
          <ul>
            {sub.rejected.map((r, i) => (
              <li key={i}>
                <b>{r.name}</b>: {r.reason}
              </li>
            ))}
          </ul>
        </details>
      )}
      {subDeleting === sub.id && (
        <div
          className="row-confirm"
          role="alert"
          onKeyDown={(e) => {
            if (e.key !== "Escape") return;
            setSubDeleting(undefined);
            focusId(`sub-actions-${sub.id}`);
          }}
        >
          <span>{t("subs.confirmDelete", { name: sub.title })}</span>
          <label className="sub-with-profiles">
            <input type="checkbox" checked={withProfiles} onChange={(e) => setWithProfiles(e.target.checked)} />
            {t("subs.deleteProfiles")}
          </label>
          <button
            onClick={() =>
              void subRun("delete", async () => (await api.deleteSubscription(sub.id, withProfiles), t("subs.deleted", { name: sub.title }))).then(() => {
                setSubDeleting(undefined);
                focusId("profiles-title");
              })
            }
          >
            {t("subs.deleteSub")}
          </button>
          <button className="link" autoFocus onClick={() => setSubDeleting(undefined)}>
            {t("common.cancel")}
          </button>
        </div>
      )}
    </li>
  );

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
        <div className="head-actions">
          {profiles.length > 0 && (
            <button className="secondary" onClick={() => void measure()} disabled={measuring}>
              {measuring ? t("profiles.measuring") : t("profiles.checkLatency")}
            </button>
          )}
          <button ref={addButton} disabled={locked} onClick={() => setAdding(true)}>{t("add.open")}</button>
        </div>
      </div>

      {locked && <p className="screen-note" role="status">{t("err.LINUX_BUSY")}</p>}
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

      {fileProfile && <ProfileFile profile={fileProfile} close={msg=>{setFileProfile(undefined);if(msg)setNote(msg);}}/>}
      {profiles.length === 0 && subs.length === 0 ? (
        <div className="profiles-empty">
          <h2>{t("common.noProfiles")}</h2>
          <p className="muted">{t("profiles.emptyText")}</p>
          {!linux && <button className="secondary" disabled={locked} onClick={onRestore}>{t("settings.backupImport")}</button>}
          <button disabled={locked} onClick={() => setAdding(true)}>{t("add.open")}</button>
        </div>
      ) : (
        <ul className="profile-list">
          {grouped && manual.length > 0 && (
            <li className="ghead">
              <div className="ghead-line">
                <b>{t("profiles.manual")}</b>
              </div>
            </li>
          )}
          {manual.map(row)}
          {subs.map((sub) => {
            const own = profiles.filter((p) => fromSub.get(p.id) === sub);
            return (
              <Fragment key={sub.id}>
                {subHead(sub)}
                {own.length === 0 ? <li className="gempty">{t("subs.empty")}</li> : own.map(row)}
              </Fragment>
            );
          })}
        </ul>
      )}

      {review && <ShareReview review={review} onCancel={cancelShare} onConfirm={confirmShare} />}
      {adding && !locked && (
        <AddProfile
          onClose={() => setAdding(false)}
          onImported={(p) => imported(p, t("profiles.imported", { name: p.name }))}
          onSubscribed={(sub) => {
            setAdding(false);
            setNote(t("subs.added", { name: sub.title, n: sub.profileIds?.length ?? 0 }));
            if (sub.profileIds?.[0]) setFresh(sub.profileIds[0]);
            void loadSubs();
            onChanged();
          }}
        />
      )}
    </div>
  );
}
