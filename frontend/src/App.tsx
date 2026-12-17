import { useCallback, useEffect, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { api, message, on, type Operation, type Link, type Profile, type ReleaseOffer, type SessionState, type Traffic } from "./api";
import { idle, SessionFeed } from "./traffic";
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

function ReleaseActions({ offer, dialog, onDismiss }: { offer: ReleaseOffer; dialog?: boolean; onDismiss?: () => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const act = async (choice: "open" | "later" | "skip") => {
    if (busy) return;
    setBusy(true);
    setError(undefined);
    try {
      if (choice === "open") await api.openRelease(offer.version);
      else {
        await api.dismissRelease(offer.version, choice === "skip");
        onDismiss?.();
      }
    } catch (e) {
      setError(choice === "open" ? t("app.releaseOpenFailed") : message(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      {error && <span className="release-error" role="alert">{error}</span>}
      <button type="button" className="link" aria-disabled={busy} autoFocus={dialog} onClick={() => void act("later")}>{t("app.releaseLater")}</button>
      <button type="button" className="link" aria-disabled={busy} onClick={() => void act("skip")}>{t("app.releaseSkip")}</button>
      <button type="button" aria-disabled={busy} onClick={() => void act("open")}>{t("app.releaseOpen")}</button>
    </>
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
  const [startError, setStartError] = useState<string>();
  const [failover, setFailover] = useState<{ from: string; to: string }>();
  const [tab, setTab] = useState<Tab>("status");
  const [expand, setExpand] = useState<string>(); // a profile Rules asked Profiles to open
  const [release, setRelease] = useState<ReleaseOffer | null>(null);
  const [releaseDialog, setReleaseDialog] = useState<ReleaseOffer>();
  const [backupRevision, setBackupRevision] = useState(0);
  const [guide, setGuide] = useState<"auto" | "help" | "intro" | null>(initialGuide);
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
    } catch {
      /* the link banner explains an unreachable service */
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
        setLoaded(false);
        setAdd(undefined);
      } else if (!lastLink?.up) {
        // Down and up can arrive in one React batch during a fast redial.
        void refresh();
      }
      lastLink = l;
      setLink(l);
    };
    const refreshRelease = () => void api.release().then(setRelease, () => undefined);
    const showActivatedRelease = () => void api.takeReleaseActivation().then((offer) => {
      if (offer) setReleaseDialog(offer);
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
      on<Link>("service.link", updateLink),
      on<SessionState>("session.state", (e) => {
        if (lastLink && !lastLink.up) return;
        session.state(e);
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
    });
    refreshRelease();
    showActivatedRelease();
    return () => {
      active = false;
      ++refreshId.current;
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
  const autoIntro = guide === "auto" && ready && !hasProfiles && tab === "status" && clipChecked && !clip && !releaseDialog;
  const showGuide = guide === "help" || guide === "intro" || autoIntro;
  const closeGuide = (target?: "status" | "profiles") => {
    if (guide !== "help") rememberIntro();
    setGuide(null);
    if (target) setTab(target);
    if (target === "profiles") setAdd("requested");
    else if (target === "status" || autoIntro) {
      requestAnimationFrame(() => {
        if (!document.querySelector('[role="dialog"]')) document.getElementById("tab-status")?.focus({ preventScroll: true });
      });
    }
  };

  const panel = (id: Tab, body: ReactNode) => (
    <div role="tabpanel" id={`panel-${id}`} aria-labelledby={`tab-${id}`} hidden={tab !== id} className={`panel panel-${id}`}>
      {body}
    </div>
  );

  return (
    <>
      <header className="topbar">
        <span className="brand">Splitway</span>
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
        <button type="button" className="help-button" aria-haspopup="dialog" onClick={() => setGuide("help")}>
          {t("help.guide")}
        </button>
      </header>
      <div className="global-notices">
        {!link.up && link.starting && (
          <div className="banner warn service-banner" role="status">
            <span className="spinner" aria-hidden="true" />
            <span>{t("app.starting")}</span>
          </div>
        )}
        {!link.up && !link.starting && (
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
        {link.up && release && (
          <div className="banner done service-banner release-banner" role="status">
            <span>{t("app.releaseAvailable", { version: release.version })}</span>
            <ReleaseActions key={release.version} offer={release} />
          </div>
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
        {link.up && (
          <>
            {panel(
              "status",
              <Status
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
              <Profiles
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
              <Settings onChanged={() => {
                setBackupRevision((revision) => revision + 1);
                void refresh();
              }} />,
            )}
          </>
        )}
      </main>
      {showGuide && (
        <Help
          intro={guide !== "help"}
          automatic={autoIntro}
          target={ready ? (hasProfiles ? "status" : "profiles") : undefined}
          onStart={() => setGuide("intro")}
          onClose={closeGuide}
        />
      )}
      {!showGuide && !add && releaseDialog && (
        <Window title={t("settings.updates")} width={490} onClose={() => setReleaseDialog(undefined)}
          foot={<>
            <span className="grow" />
            <ReleaseActions key={releaseDialog.version} dialog offer={releaseDialog} onDismiss={() => setReleaseDialog(undefined)} />
          </>}>
          <p>{t("app.releaseAvailable", { version: releaseDialog.version })}</p>
        </Window>
      )}
    </>
  );
}
