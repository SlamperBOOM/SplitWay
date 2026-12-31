import { useCallback, useEffect, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { api, linux, message, on, type Operation, type Link, type Profile, type ReleaseOffer, type SessionState, type Traffic, type UpdateAction, type UpdateProgress } from "./api";
import { idle, SessionFeed } from "./traffic";
import { Menu } from "./views/Menu";
import { Help } from "./views/Help";
import { Policy } from "./views/Policy";
import { Profiles } from "./views/Profiles";
import { Settings } from "./views/Settings";
import { Status } from "./views/Status";
import { Window } from "./views/Window";
import { errorText, setLanguage, t, useLang } from "./i18n";
import "./styles.css";

type Tab = "status" | "profiles" | "rules" | "settings";
const tabs: Tab[] = ["status", "profiles", "rules", "settings"];

const onboardingKey = "splitway.onboarding.v1";
function initialGuide() {
  try {
    if (localStorage.getItem(onboardingKey) === "seen") return null;
  } catch {
    // The WebView may deny storage access. App state still covers this run.
  }
  return "auto" as const;
}

function rememberIntro() {
  try {
    localStorage.setItem(onboardingKey, "seen");
  } catch {
    // Manual help remains available even without storage.
  }
}

function installResult(progress: UpdateProgress) {
  const { phase, version } = progress;
  switch (phase) {
    case "installed": return t("app.releaseInstalled", { version });
    case "installFailed": return t("app.releaseInstallFailed", { version });
    case "installCancelled": return t("app.releaseInstallCancelled", { version });
    case "reboot": return t("app.releaseReboot", { version });
  }
}

function releaseStatus(offer: ReleaseOffer, progress?: UpdateProgress) {
  const { version } = offer;
  switch (progress?.phase) {
    case "checking": return t("app.releaseVerifying");
    case "downloading": {
      if (progress.total <= 0) return t("app.releasePending");
      const percent = Math.min(100, Math.floor(100 * progress.bytes / progress.total));
      return t("app.releaseDownloading", { percent });
    }
    case "cancelled": return t("app.releaseCancelled");
    case "failed":
      switch (progress.reason) {
        case "dns": return t("app.updateDns");
        case "timeout": return t("app.updateTimeout");
        case "tls": case "redirect": return t("app.updateConnection");
        case "network": case "incomplete": return t("app.updateInterrupted");
        case "http": return t("app.updateUnavailable");
        case "storage": return t("app.updateStorage");
        case "signature": return t("app.updateSignature");
        case "metadata": return t("app.updateMetadata");
        case "checksum": case "size": return t("app.updateIntegrity");
        default: return t("app.releaseDownloadFailed");
      }
    case "ready": return t("app.releaseReady", { version });
    case "installing": return t("app.releaseInstalling");
    default: return (progress && installResult(progress)) || t("app.releaseAvailable", { version });
  }
}

interface ReleaseProps {
  offer: ReleaseOffer;
  progress?: UpdateProgress;
  onDismiss: () => void;
  onStart: () => void;
  openDialog?: () => void; // banner only
  closeDialog?: () => void;
}

const appIcon = new URL("../../tools/mkicon/app.svg", import.meta.url).href;

function ReleaseActions({ offer, progress, onDismiss, onStart, openDialog, closeDialog }: ReleaseProps) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [confirm, setConfirm] = useState(false);
  const current = offer.downloadable && progress?.version === offer.version ? progress : undefined;
  const phase = current?.phase;
  const downloading = phase === "checking" || phase === "downloading";
  const failed = phase === "failed" || phase === "installFailed";
  const retry = failed || phase === "cancelled" || phase === "installCancelled";
  const confirming = !!closeDialog && confirm && phase === "ready";
  const locked = phase === "installing" || phase === "installed" || phase === "reboot";

  const act = async (choice: "open" | "later" | "skip" | UpdateAction) => {
    if (busy || (choice === "install" && !confirming)) return;
    setBusy(true);
    setError(undefined);
    try {
      if (choice === "open") await api.openRelease(offer.version);
      else if (choice === "later" || choice === "skip") {
        await api.dismissRelease(offer.version, choice === "skip");
        onDismiss();
      } else {
        setConfirm(false);
        await api.updateAction(offer.version, choice);
        if (choice === "download") onStart();
      }
    } catch (e) {
      if (choice === "open") setError(t("app.releaseOpenFailed"));
      else if (choice === "later" || choice === "skip") setError(message(e));
      else setError(t("app.releaseActionFailed"));
    } finally {
      setBusy(false);
    }
  };

  function primaryAction() {
    if (downloading) return (
      <button type="button" className="secondary" aria-disabled={busy} onClick={() => void act("cancel")}>
        {t("app.releaseCancelDownload")}
      </button>
    );
    if (locked) return null;
    if (openDialog) return (
      <button type="button" aria-haspopup="dialog" disabled={busy} onClick={openDialog}>{t("app.releaseDetails")}</button>
    );
    if (!offer.downloadable) return null;
    if (confirming) return (
      <button type="button" key="confirm" aria-describedby="install-warning" disabled={busy} onClick={() => void act("install")}>
        {t("app.releaseInstall")}
      </button>
    );
    if (phase === "ready") return (
      <button type="button" key="review" disabled={busy} onClick={() => setConfirm(true)}>{t("app.releasePrepareInstall")}</button>
    );
    return (
      <button type="button" key="download" disabled={busy} onClick={() => void act("download")}>
        {t(retry ? "app.releaseRetry" : "app.releaseDownload")}
      </button>
    );
  }

  const status = releaseStatus(offer, current);
  const promptDownload = offer.downloadable && !phase;
  const showOptions = !confirming && !locked && !downloading;
  const github = (
    <button type="button" className={offer.downloadable ? "link release-source" : undefined} aria-disabled={busy} onClick={() => void act("open")}>
      {t("app.releaseOpen")}
    </button>
  );
  const actions = (
    <>
      {error && <span className="release-error" role="alert">{error}</span>}
      {showOptions && (
        <button type="button" className="link" aria-disabled={busy} onClick={() => void act("skip")}>{t("app.releaseSkip")}</button>
      )}
      <div className="release-actions">
        {!downloading && phase !== "installing" && (
          <button type="button" className="link" aria-disabled={busy} autoFocus={!!closeDialog}
            key={confirming ? "defer" : "later"} onClick={() => void act("later")}>
            {t(locked ? "common.dismiss" : "app.releaseLater")}
          </button>
        )}
        {showOptions && !offer.downloadable && !openDialog && github}
        {openDialog && downloading && (
          <button type="button" className="link" aria-haspopup="dialog" onClick={openDialog}>{t("app.releaseDetails")}</button>
        )}
        {primaryAction()}
      </div>
    </>
  );

  const meter = (downloading || phase === "installing") && (
    <progress className="release-progress" aria-label={status}
      value={phase === "downloading" && current && current.total > 0 ? current.bytes : undefined}
      max={current && current.total > 0 ? current.total : 1} />
  );

  if (closeDialog) return (
    <Window title={t("settings.updates")} width={400} onClose={closeDialog} foot={actions}>
      <div className="release-summary">
        <img src={appIcon} width={52} height={52} alt="" />
        <div role="status" className={failed ? "release-error" : undefined}>
          {promptDownload ? t("app.downloadQuestion", { version: offer.version }) : status}
        </div>
        {meter}
      </div>
      {promptDownload && <p>{t("app.downloadNote")}</p>}
      {!offer.downloadable && <p>{t("app.releaseUnavailable")}</p>}
      {showOptions && offer.downloadable && github}
      {confirming && <p id="install-warning" className="banner warn" role="alert">{t("app.releaseInstallWarning")}</p>}
    </Window>
  );
  return (
    <div className={`banner ${failed ? "error" : "done"} service-banner release-banner`}>
      <span role="status">{status}{meter}</span>
      {actions}
    </div>
  );
}

// The firewall outlives both the profile and this window. Only service.link
// can clear the banner, even when UnlockNetwork returns successfully.
function NetworkBlock() {
  const [confirm, setConfirm] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string>();
  const close = () => {
    if (!busy) setConfirm(false);
  };
  const unlock = async () => {
    if (busy || !confirm) return;
    setBusy(true);
    setFailure(undefined);
    try {
      await api.unlockNetwork();
      setConfirm(false);
    } catch (e) {
      setFailure(message(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="banner error service-banner">
      <span role="alert">{t("linux.blocked")}</span>
      <button type="button" aria-haspopup="dialog" onClick={() => { setFailure(undefined); setConfirm(true); }}>
        {t("linux.unlock")}
      </button>
      {confirm && (
        <Window title={t("linux.unlockTitle")} onClose={close} width={480} foot={
          <>
            <button type="button" className="link" autoFocus disabled={busy} onClick={close}>{t("common.cancel")}</button>
            <button type="button" aria-describedby="unlock-warning" disabled={busy} onClick={() => void unlock()}>{t("linux.unlock")}</button>
          </>
        }>
          <p id="unlock-warning">{t("linux.unlockWarning")}</p>
          {failure && <div className="banner error" role="alert">{failure}</div>}
        </Window>
      )}
    </div>
  );
}

export function App() {
  useLang(); // a language change re-renders the whole window
  const [link, setLink] = useState<Link>({ up: false });
  const [profiles, setProfiles] = useState<Profile[]>([]);
  const [operation, setOperation] = useState<Operation>({ kind: "", revision: 0 });
  const [status, setStatus] = useState(idle);
  const [session] = useState(() => new SessionFeed(setStatus));
  // lastError stays visible until the user dismisses it (data-model: Failed is transient).
  const [error, setError] = useState<string>();
  const [startingService, setStartingService] = useState(false);
  const [startError, setStartError] = useState<string>();
  const [failover, setFailover] = useState<{ from: string; to: string }>();
  const [tab, setTab] = useState<Tab>("status");
  const [expand, setExpand] = useState<string>(); // a profile Rules asked Profiles to open
  const [release, setRelease] = useState<ReleaseOffer | null>(null);
  const [releaseDialog, setReleaseDialog] = useState<ReleaseOffer>();
  const [progress, setProgress] = useState<UpdateProgress>();
  const [transfer, setTransfer] = useState<ReleaseOffer>();
  const [backupRevision, setBackupRevision] = useState(0);
  const [guide, setGuide] = useState<"auto" | "help" | "about" | "intro" | null>(initialGuide);
  const [loaded, setLoaded] = useState(false);
  const [clipChecked, setClipChecked] = useState(false);
  const [add, setAdd] = useState<"requested" | "open">();
  const refreshId = useRef(0);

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
    const id = ++refreshId.current;
    try {
      const [ps, set] = await Promise.all([api.listProfiles(), api.getSettings(), session.refresh(api.status)]);
      if (id !== refreshId.current) return;
      setProfiles(ps);
      setLanguage(set.language);
      setLoaded(true);
    } catch (e) {
      if (linux && id === refreshId.current) setError(message(e));
    }
  }, [session]);

  useEffect(() => {
    let lastLink: Link | undefined;
    let active = true;
    const updateLink = (l: Link) => {
      // A start the GUI asked for ran out of time: say so next to the button (T142).
      if (lastLink?.starting && !l.starting && !l.up) setStartError(t("app.startTimeout"));
      if (l.starting || l.up) setStartError(undefined);
      if (!l.up) {
        ++refreshId.current;
        session.reset();
        setFailover(undefined);
        setLoaded(false);
        setAdd(undefined);
      } else if (!lastLink?.up) {
        // Down and up can arrive in one React batch during a fast redial.
        void refresh();
      }
      lastLink = l;
      setLink(l);
    };
    let releaseRevision = 0;
    let progressRevision = 0;
    let initialRelease = true;
    const refreshRelease = () => {
      const id = ++releaseRevision;
      const before = progressRevision;
      // A verified package can be restored before this WebView subscribes.
      void Promise.all([api.release(), api.updateProgress().catch(() => undefined)]).then(([offer, next]) => {
        if (!active || id !== releaseRevision) return;
        setRelease(offer);
        // Startup can also report the result of an install without an offer.
        if (before === progressRevision && next?.phase && (initialRelease || next.version === offer?.version)) {
          setProgress(next);
        }
        initialRelease = false;
      }, () => undefined);
    };
    const showActivatedRelease = () => void api.takeReleaseActivation().then((offer) => {
      if (offer && active) {
        setReleaseDialog(offer);
        refreshRelease();
      }
    }, () => undefined);
    let revision = 0;
    const updateOperation = (next: Operation) => {
      if (!active || next.revision <= revision) return;
      revision = next.revision;
      setOperation(next);
      // The reply can precede the event, or a timeout can leave the outcome unknown.
      if (!next.kind && lastLink?.up) void session.refresh(api.status).catch(() => undefined);
    };
    const offs = [
      on<Operation>("session.operation", updateOperation),
      on("release.changed", refreshRelease),
      on("release.opened", showActivatedRelease),
      on<UpdateProgress>("release.progress", (next) => {
        ++progressRevision;
        setProgress(next);
      }),
      on<Link>("service.link", updateLink),
      on<SessionState>("session.state", (e) => {
        if (lastLink && !lastLink.up) return;
        session.state(e);
        if (e.state === "Connecting" || e.state === "Disconnected") setFailover(undefined);
        // Reconnect attempt errors are shown in the Reconnecting banner, not as a failure.
        if (e.error && e.state !== "Reconnecting") setError(errorText(e.error.code, e.error.message));
        if (e.state === "Connected") {
          setError(undefined);
          void session.refresh(api.status).catch(() => undefined); // the event has no start time
        }
      }),
      on<Traffic>("session.traffic", (reading) => {
        if (lastLink?.up) session.traffic(reading);
      }),
      on<{ from: string; to: string }>("session.failover", setFailover),
    ];
    void api.operation().then(updateOperation, () => undefined);
    void api.link().then((l) => {
      if (active && !lastLink) updateLink(l);
    }, () => {
      if (linux && active && !lastLink) updateLink({ up: false, reason: "unavailable" });
    });
    window.addEventListener("focus", refreshRelease);
    refreshRelease();
    // StrictMode can dispose the first effect before a one-shot activation resolves.
    queueMicrotask(() => { if (active) showActivatedRelease(); });
    return () => {
      active = false;
      ++refreshId.current;
      window.removeEventListener("focus", refreshRelease);
      offs.forEach((off) => off());
    };
  }, [refresh, session]);

  // Clipboard offer (US4): checked when the window gains focus; nothing is sent until "Import".
  const [clip, setClip] = useState<{ kind: "offer" | "done" | "error"; text: string }>();
  useEffect(() => {
    if (!link.up) {
      setClipChecked(false);
      return;
    }
    let latest = 0;
    const check = () => {
      const id = ++latest;
      void api.clipboardOffer().then((yes) => {
        if (id !== latest) return;
        setClip((c) => (yes ? { kind: "offer", text: t("clip.offer") } : c?.kind === "offer" ? undefined : c));
      }, () => undefined).finally(() => {
        if (id === latest) setClipChecked(true);
      });
    };
    check();
    window.addEventListener("focus", check);
    return () => {
      ++latest;
      window.removeEventListener("focus", check);
    };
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

  // An existing profile settles first run even if it is later removed. Leaving
  // Status before loading finishes only suppresses the prompt for this run.
  const hasProfiles = profiles.length > 0;
  useEffect(() => {
    if (loaded && hasProfiles) rememberIntro();
  }, [loaded, hasProfiles]);
  useEffect(() => {
    if (guide === "auto" && (tab !== "status" || (loaded && hasProfiles))) setGuide(null);
  }, [guide, tab, loaded, hasProfiles]);

  const ready = link.up && loaded;
  const networkBlocked = linux && link.up && !!link.blocked;
  const autoIntro = guide === "auto" && ready && !networkBlocked && !hasProfiles && tab === "status" && clipChecked && !clip && !releaseDialog;
  const showGuide = guide === "about" || guide === "help" || guide === "intro" || autoIntro;
  const [restore, requestRestore] = useState(0);
  const openRestore = () => { setTab("settings"); requestRestore(n=>n+1); };
  const closeGuide = (target?: "status" | "profiles" | "restore") => {
    if (guide === "intro" || autoIntro) rememberIntro();
    setGuide(null);
    if (target === "restore") return openRestore();
    if (target) setTab(target);
    if (target === "profiles") setAdd("requested");
    else if (target === "status" || autoIntro) {
      requestAnimationFrame(() => {
        if (!document.querySelector('[role="dialog"]')) document.getElementById("tab-status")?.focus({ preventScroll: true });
      });
    }
  };

  // A manual download can outlive its dialog even with automatic checks off.
  const banner = transfer && transfer.version === progress?.version ? transfer : release;
  const result = progress && installResult(progress);
  const releaseProps = (offer: ReleaseOffer) => ({
    offer, progress,
    onStart: () => setTransfer(offer),
    onDismiss: () => {
      setTransfer((old) => old?.version === offer.version ? undefined : old);
      setReleaseDialog((old) => old?.version === offer.version ? undefined : old);
      if (result && progress?.version === offer.version) setProgress(undefined);
    },
  });

  const panel = (id: Tab, body: ReactNode) => (
    <div role="tabpanel" id={`panel-${id}`} aria-labelledby={`tab-${id}`} hidden={tab !== id} className={`panel panel-${id}`}>
      {body}
    </div>
  );

  return (
    <>
      <header className="topbar">
        <span className="brand">{linux ? "SplitWay" : "Splitway"}</span>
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
        <Menu className="help-button" label={t("help.guide")} items={[
          { label: t("help.guide"), onSelect: () => setGuide("help") },
          { label: t("about.title"), onSelect: () => setGuide("about") },
        ]} />
      </header>
      <div className="global-notices">
        {networkBlocked && <NetworkBlock />}
        {!link.up && link.starting && (
          <div className="banner warn service-banner" role="status">
            <span className="spinner" aria-hidden="true" />
            <span>{t("app.starting")}</span>
          </div>
        )}
        {!linux && !link.up && !link.starting && (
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
        {result && progress && banner?.version !== progress.version && releaseDialog?.version !== progress.version && (
          <div className={`banner ${progress.phase === "installFailed" ? "error" : "done"} service-banner`} role="status">
            <span>{result}</span>
            <button type="button" className="link" onClick={() => setProgress(undefined)}>{t("common.dismiss")}</button>
          </div>
        )}
        {banner && (
          <ReleaseActions key={banner.version} {...releaseProps(banner)} openDialog={() => setReleaseDialog(banner)} />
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
      </div>
      <main>
        {linux && !link.up && link.reason && (
          <div className="status-empty" role="alert">
            <h1>{t("app.serviceStopped")}</h1>
            {link.reason === "access" ? <p>{t("linux.access")}</p> : (
              <>
                <p>{t("linux.socket")}</p>
                <button type="button" disabled={startingService} onClick={() => {
                  setStartingService(true);
                  setStartError(undefined);
                  void api.startService().catch((e) => setStartError(message(e))).finally(() => setStartingService(false));
                }}>
                  {t(startingService ? "app.starting" : "app.startService")}
                </button>
                {startError && <p className="muted">{startError}</p>}
              </>
            )}
          </div>
        )}
        {link.up && (
          <>
            {panel(
              "status",
              <Status
                networkBlocked={networkBlocked}
                operation={operation}
                status={status}
                profiles={profiles}
                error={error}
                visible={tab === "status"}
                onDismissError={() => setError(undefined)}
                onOpenProfiles={() => setTab("profiles")}
              />,
            )}
            {panel(
              "profiles",
              <Profiles onRestore={openRestore}
                profiles={profiles}
                status={status}
                visible={tab === "profiles"}
                onChanged={refresh}
                expand={expand}
                onExpanded={() => setExpand(undefined)}
                add={add}
                setAdding={(open) => setAdd(open ? "open" : undefined)}
              />,
            )}
            {panel(
              "rules",
              <Policy
                profiles={profiles}
                status={status}
                backupRevision={backupRevision}
                visible={tab === "rules"}
                onOpenProfile={(id) => {
                  setExpand(id);
                  setTab("profiles");
                }}
              />,
            )}
            {panel(
              "settings",
              <Settings restore={restore} onRelease={setReleaseDialog} onChanged={() => {
                setBackupRevision((revision) => revision + 1);
                void refresh();
              }} />,
            )}
          </>
        )}
      </main>
      {showGuide && (
        <Help
          intro={guide === "intro" || autoIntro}
          about={guide === "about"}
          automatic={autoIntro}
          target={ready ? (hasProfiles ? "status" : "profiles") : undefined}
          onStart={() => setGuide("intro")}
          onClose={closeGuide}
        />
      )}
      {!showGuide && !add && releaseDialog && (
        <ReleaseActions key={releaseDialog.version} {...releaseProps(releaseDialog)} closeDialog={() => setReleaseDialog(undefined)} />
      )}
    </>
  );
}
