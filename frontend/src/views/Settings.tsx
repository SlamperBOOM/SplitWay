import { useEffect, useState, type ReactNode } from "react";
import { Archive, Automatic } from "./Archive";
import { linux, api, message, notificationCategories, type ReleaseOffer, type Settings as SettingsData } from "../api";
import { setLanguage, t, type Language } from "../i18n";
import { Window } from "./Window";
import { getTheme, setTheme, type Theme } from "../theme";

function Row({ id, title, hint, control, collapsibleHint }: {
  id: string; title: string; hint: string; control: ReactNode; collapsibleHint?: boolean;
}) {
  return (
    <div className="set-row">
      <div className="set-text">
        <label htmlFor={id}>{title}</label>
        {collapsibleHint ? (
          <details className="category-hint">
            <summary aria-label={title + " — " + t("app.releaseDetails")}>i</summary>
            <p id={`${id}-hint`}>{hint}</p>
          </details>
        ) : <p id={`${id}-hint`}>{hint}</p>}
      </div>
      {control}
    </div>
  );
}

const cancel = (onClose: () => void) => (
  <button type="button" className="link" onClick={onClose}>
    {t("common.cancel")}
  </button>
);

/** "Save copy": the passwords live only in this window and go away with it (US9). */
function SaveBackup({ onClose, onDone }: { onClose: () => void; onDone: (note: string) => void }) {
  const [pw, setPw] = useState("");
  const [pw2, setPw2] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const short = [...pw].length < 10;

  const save = async () => {
    setError(undefined);
    setBusy(true);
    try {
      if (await api.exportBackup(pw)) onDone(t("settings.backupSaved"));
    } catch (e) {
      setPw("");
      setPw2("");
      setError(message(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Window
      title={t("settings.backupExport")}
      onClose={onClose}
      width={480}
      foot={
        <>
          <span className="grow" />
          {cancel(onClose)}
          <button type="submit" form="backup-save" disabled={busy || short || pw !== pw2}>
            {t("settings.backupSave")}
          </button>
        </>
      }
    >
      <form
        id="backup-save"
        className="win-form"
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <p className="muted">{t("settings.backupExportText")}</p>
        <input type="password" autoComplete="new-password" aria-label={t("settings.backupPassword")} placeholder={t("settings.backupPassword")} value={pw} onChange={(e) => setPw(e.target.value)} />
        <input type="password" autoComplete="new-password" aria-label={t("settings.backupPassword2")} placeholder={t("settings.backupPassword2")} value={pw2} onChange={(e) => setPw2(e.target.value)} />
        {pw2 && pw !== pw2 && <p className="field-error">{t("settings.backupMismatch")}</p>}
        {error && (
          <div className="banner error" role="alert">
            <span>{error}</span>
          </div>
        )}
      </form>
    </Window>
  );
}

/** "Restore from copy": file, password and how to restore; replace asks once more. */
function RestoreBackup({ onClose, onDone }: { onClose: () => void; onDone: (note: string) => void }) {
  const [file, setFile] = useState("");
  const [pw, setPw] = useState("");
  const [mode, setMode] = useState<"merge" | "replace">("merge");
  const [confirm, setConfirm] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();

  const restore = async () => {
    setError(undefined);
    setConfirm(false);
    setBusy(true);
    try {
      const n = await api.importBackup(pw, mode);
      onDone(t("settings.backupDone", { profiles: n.profiles, policies: n.policies, lists: n.lists }));
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Window
      title={t("settings.backupImport")}
      onClose={onClose}
      width={480}
      foot={
        <>
          <span className="grow" />
          {cancel(onClose)}
          <button type="submit" form="backup-restore" disabled={busy || !file || !pw || confirm}>
            {t("settings.backupRestore")}
          </button>
        </>
      }
    >
      <form
        id="backup-restore"
        className="win-form"
        onSubmit={(e) => {
          e.preventDefault();
          if (mode === "replace") setConfirm(true);
          else void restore();
        }}
      >
        <div className="win-file">
          <button type="button" className="secondary" autoFocus onClick={() => void api.pickBackup().then((f) => f && setFile(f), (e) => setError(message(e)))}>
            {t("settings.backupChoose")}
          </button>
          {file && <span title={file}>{file}</span>}
        </div>
        <input type="password" autoComplete="current-password" aria-label={t("settings.backupPasswordIn")} placeholder={t("settings.backupPasswordIn")} value={pw} onChange={(e) => setPw(e.target.value)} />
        <fieldset className="choice">
          <legend className="sr-only">{t("settings.backupMode")}</legend>
          {(["merge", "replace"] as const).map((m) => (
            <label key={m}>
              <input type="radio" name="backup-mode" checked={mode === m} onChange={() => setMode(m)} />
              <span>
                {t(m === "merge" ? "settings.backupMerge" : "settings.backupReplace")} <small>— {t(m === "merge" ? "settings.backupMergeHint" : "settings.backupReplaceHint")}</small>
              </span>
            </label>
          ))}
        </fieldset>
        {confirm && (
          <div
            className="row-confirm"
            role="alert"
            onKeyDown={(e) => {
              if (e.key === "Escape") {
                e.stopPropagation();
                setConfirm(false);
              }
            }}
          >
            <span>{t("settings.backupConfirmReplace")}</span>
            <button type="button" onClick={() => void restore()}>
              {t("settings.backupReplaceAll")}
            </button>
            <button type="button" className="link" autoFocus onClick={() => setConfirm(false)}>
              {t("common.cancel")}
            </button>
          </div>
        )}
        {error && (
          <div className="banner error" role="alert">
            <span>{error}</span>
          </div>
        )}
      </form>
    </Window>
  );
}

function ManualReleaseCheck({ onRelease }: { onRelease: (offer: ReleaseOffer) => void }) {
  const [offer, setOffer] = useState<ReleaseOffer | null>();
  const [checking, setChecking] = useState(false);
  const [error, setError] = useState<string>();

  const check = async () => {
    if (checking) return;
    setChecking(true);
    setError(undefined);
    setOffer(undefined);
    try {
      const next = await api.checkReleaseNow();
      setOffer(next);
      if (next?.downloadable) onRelease(next);
    } catch (e) {
      setError(message(e));
    } finally {
      setChecking(false);
    }
  };

  return (
    <div className="manual-update">
      <div className="inline-actions">
        <button id="set-check-release" type="button" className="secondary" aria-describedby="set-check-release-hint release-status"
          disabled={checking} onClick={() => void check()}>
          {t("settings.checkRelease")}
        </button>
        {offer && <button type="button" onClick={() => void api.openRelease(offer.version).catch(() => setError(t("app.releaseOpenFailed")))}>
          {t("app.releaseOpen")}
        </button>}
      </div>
      <div id="release-status" className="action-status" role="status">
        {checking && t("app.releaseChecking")}
        {offer === null && t("app.releaseCurrent")}
        {offer && t("app.releaseAvailable", { version: offer.version })}
        {error && <div className="field-error">{error}</div>}
      </div>
    </div>
  );
}

function SampleNotification({ saving }: { saving: boolean }) {
  const [state, setState] = useState<"idle" | "sending" | "sent">("idle");
  const [error, setError] = useState<string>();
  const send = async () => {
    if (state === "sending") return;
    setState("sending");
    setError(undefined);
    try {
      await api.sendSampleNotification();
      setState("sent");
    } catch (e) {
      setState("idle");
      setError(message(e));
    }
  };
  return (
    <>
      <button id="set-notify-sample" type="button" className="secondary" aria-describedby="set-sample-status"
        disabled={saving || state === "sending"} onClick={() => void send()}>
        {t("settings.sendSample")}
      </button>
      <span id="set-sample-status" className="action-status" role="status">
        {!error && t(state === "sent" ? "settings.sampleSent" : "settings.sampleHint")}
        {error && <span className="field-error">{error}</span>}
      </span>
    </>
  );
}

const sections = ["general", "notifications", "updates", "backup", "diagnostics"] as const;

export function Settings({ onChanged, onRelease, restore }: { restore: number; onChanged: () => void; onRelease: (offer: ReleaseOffer) => void }) {
  const [settings, setSettings] = useState<SettingsData>();
  const [saving, setSaving] = useState(false);
  const [section, setSection] = useState<typeof sections[number]>("general");
  const [theme, selectTheme] = useState(getTheme);
  const disabledNotifications = settings?.disabledNotifications ?? [];
  const [error, setError] = useState<string>();
  const [note, setNote] = useState<string>();
  const [backupNote, setBackupNote] = useState<string>();
  const [backup, setBackup] = useState<"save" | "restore">();

  useEffect(() => { if (restore) { setSection("backup"); setBackup("restore"); } }, [restore]);
  const loadSettings = () => {
    api.getSettings().then(setSettings, (e) => setError(message(e)));
  };
  useEffect(loadSettings, []);

  // Keep the last confirmed values until the service accepts the patch.
  // A second category edit must use the list returned by the first one.
  const save = async (change: Partial<SettingsData>) => {
    if (saving) return;
    setSaving(true);
    setError(undefined);
    try {
      const saved = await api.setSettings(change);
      setSettings(saved);
      setLanguage(saved.language); // the tray follows through the GUI's status cache
    } catch (e) {
      setError(message(e));
    } finally {
      setSaving(false);
    }
  };

  const exportLogs = async () => {
    setError(undefined);
    setNote(undefined);
    try {
      if (await api.saveTextFile(await api.exportLogs(), "splitway-logs.txt")) setNote(t("settings.logsSaved"));
    } catch (e) {
      setError(message(e));
    }
  };

  // invert: the switch shows the opposite of the stored flag ("Notifications" = not muted).
  const toggle = (id: string, key: "startWithWindows" | "connectOnStart" | "keepRunning" | "muteNotifications" | "presetUpdates", invert = false) =>
    settings && (
      <input
        id={id}
        type="checkbox"
        role="switch"
        className="switch"
        aria-describedby={`${id}-hint`}
        disabled={saving}
        checked={settings[key] !== invert}
        onChange={(e) => void save({ [key]: e.target.checked !== invert })}
      />
    );

  const done = (text: string) => {
    if (backup === "restore") {
      // Replacing a backup can change the entire list of disabled categories.
      setSettings(undefined);
      loadSettings();
      onChanged();
    }
    setBackup(undefined);
    setBackupNote(text);
  };

  return (
    <div className="screen settings-screen">
      <div className="screen-head">
        <div className="screen-title">
          <h1>{t("tab.settings")}</h1>
        </div>
      </div>
      {error && (
        <div className="banner error" role="alert">
          <span>{error}</span>
          <button className="link" onClick={() => setError(undefined)}>
            {t("common.dismiss")}
          </button>
        </div>
      )}

      <nav className="section-nav" aria-label={t("tab.settings")}>
        {sections.map((key) => (
          <button key={key} type="button" aria-pressed={section === key} onClick={() => setSection(key)}>
            {t(`settings.${key}`)}
          </button>
        ))}
      </nav>

      <section hidden={section !== "general"} className="set-group" aria-labelledby="set-general">
        <h2 id="set-general">{t("settings.general")}</h2>
          <Row id="set-autostart" title={t("settings.startWithWindows")} hint={t("settings.startWithWindowsHint")} control={toggle("set-autostart", "startWithWindows")} />
          <Row id="set-connect" title={t("settings.connectOnStart")} hint={t("settings.connectOnStartHint")} control={toggle("set-connect", "connectOnStart")} />
          <Row id="set-keep" title={t("settings.keepRunning")} hint={t("settings.keepRunningHint")} control={toggle("set-keep", "keepRunning")} />
        <Row
          id="set-lang"
          title={t("settings.language")}
          hint={t("settings.languageHint")}
          control={
            settings && (
              <select id="set-lang" disabled={saving} aria-describedby="set-lang-hint" value={settings.language} onChange={(e) => void save({ language: e.target.value as Language })}>
                <option value="system">{t("settings.langSystem")}</option>
                {/* Each language names itself, so it can be found from either one. */}
                <option value="en">English</option>
                <option value="ru">Русский</option>
              </select>
            )
          }
        />
        <Row id="set-theme" title={t("settings.theme")} hint={t("settings.themeHint")} control={
          <select id="set-theme" aria-describedby="set-theme-hint" value={theme} onChange={(e) => {
            const next = e.target.value as Theme;
            setTheme(next);
            selectTheme(next);
          }}>
            <option value="system">{t("settings.themeSystem")}</option>
            <option value="light">{t("settings.themeLight")}</option>
            <option value="dark">{t("settings.themeDark")}</option>
          </select>
        } />
      </section>

      <section hidden={section !== "notifications"} className="set-group" aria-labelledby="set-notifications">
        <h2 id="set-notifications">{t("settings.notifications")}</h2>
        <Row id="set-notes" title={t("settings.showNotifications")} hint={t("settings.showNotificationsHint")} control={toggle("set-notes", "muteNotifications", true)} />
        {settings && (
          <details className="notification-types">
            <summary>
              {t("settings.types")}
              <span>{notificationCategories.filter(item => !disabledNotifications.includes(item)).length} / {notificationCategories.length}</span>
            </summary>
            {notificationCategories.map((category) => {
              const id = `set-notify-${category}`;
              return (
                <Row key={category} id={id} collapsibleHint title={t(`settings.notify.${category}`)} hint={t(`settings.notify.${category}.hint`)}
                  control={
                    <input id={id} type="checkbox" className="category-check" aria-describedby={`${id}-hint`}
                      disabled={saving || settings.muteNotifications} checked={!disabledNotifications.includes(category)}
                      onChange={(e) => void save({
                        disabledNotifications: e.target.checked
                          ? disabledNotifications.filter((item) => item !== category)
                          : [...disabledNotifications, category],
                      })} />
                  }
                />
              );
            })}
          </details>
        )}
        {settings && (
          <div className="notification-sample">
            <button id="set-notify-reset" type="button" className="secondary"
              disabled={saving || disabledNotifications.length === 0} onClick={() => void save({ disabledNotifications: [] })}>
              {t("settings.resetNotifications")}
            </button>
            {!settings.muteNotifications && <SampleNotification saving={saving} />}
          </div>
        )}
      </section>

      <section hidden={section !== "updates"} className="set-group" aria-labelledby="set-updates">
        <h2 id="set-updates">{t("settings.updates")}</h2>
        <Row id="set-app-updates" title={t("settings.appUpdates")} hint={t("settings.appUpdatesHint")} control={settings && (
          <input id="set-app-updates" type="checkbox" role="switch" className="switch"
            aria-describedby="set-app-updates-hint" disabled={saving} checked={settings.updateCheck === "on"}
            onChange={(e) => void save({ updateCheck: e.target.checked ? "on" : "off" })} />
        )} />
        <Row id="set-auto-download" title={t("settings.autoDownload")} hint={t("settings.autoDownloadHint")} control={settings && (
          <input id="set-auto-download" type="checkbox" role="switch" className="switch"
            aria-describedby="set-auto-download-hint" disabled={saving || settings.updateCheck !== "on"}
            checked={settings.autoDownload === true} onChange={(e) => void save({ autoDownload: e.target.checked })} />
        )} />
        <Row id="set-check-release" title={t("settings.release")} hint={t("settings.checkReleaseHint")} control={<ManualReleaseCheck onRelease={onRelease} />} />
        <Row id="set-preset-updates" title={t("settings.presetUpdates")} hint={t("settings.presetUpdatesHint")}
          control={toggle("set-preset-updates", "presetUpdates")} />
      </section>

      <section hidden={section !== "backup"} className="set-group" aria-labelledby="set-backup">
        <h2 id="set-backup">{t("settings.backup")}</h2>
        <Row
          id="set-save"
          title={t("settings.backupExport")}
          hint={t("settings.backupExportHint")}
          control={
            <button id="set-save" className="secondary" aria-describedby="set-save-hint" onClick={() => setBackup("save")}>
              {t("settings.backupSave")}
            </button>
          }
        />
        <Row
          id="set-restore"
          title={t("settings.backupImport")}
          hint={t("settings.backupImportHint")}
          control={
            <button id="set-restore" disabled={saving || !settings} className="secondary" aria-describedby="set-restore-hint" onClick={() => setBackup("restore")}>
              {t("settings.backupOpen")}
            </button>
          }
        />
        {!linux && section === "backup" && <Automatic revision={backup ?? "closed"} />}
        {backupNote && (
          <p className="screen-note" role="status">
            {backupNote}
          </p>
        )}
      </section>

      <section hidden={section !== "diagnostics"} className="set-group" aria-labelledby="set-diag">
        <h2 id="set-diag">{t("settings.diagnostics")}</h2>
        <Row
          id="set-logs"
          title={t("settings.logs")}
          hint={t("settings.logsHint")}
          control={
            <button id="set-logs" className="secondary" aria-describedby="set-logs-hint" onClick={() => void exportLogs()}>
              {t("settings.exportLogs")}
            </button>
          }
        />
        {note && (
          <p className="screen-note" role="status">
            {note}
          </p>
        )}
      </section>

      {!linux && backup && <Archive save={backup === "save"} onClose={() => setBackup(undefined)} onDone={done} />}
      {linux && backup === "save" && <SaveBackup onClose={() => setBackup(undefined)} onDone={done} />}
      {linux && backup === "restore" && <RestoreBackup onClose={() => setBackup(undefined)} onDone={done} />}
    </div>
  );
}
