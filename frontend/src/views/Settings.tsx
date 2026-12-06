import { useEffect, useState, type ReactNode } from "react";
import { api, message, type Settings as SettingsData } from "../api";
import { setLanguage, t, type Language } from "../i18n";

function Row({ id, title, hint, control }: { id: string; title: string; hint: string; control: ReactNode }) {
  return (
    <div className="set-row">
      <div className="set-text">
        <label htmlFor={id}>{title}</label>
        <p id={`${id}-hint`}>{hint}</p>
      </div>
      {control}
    </div>
  );
}

export function Settings({ onChanged }: { onChanged: () => void }) {
  const [settings, setSettings] = useState<SettingsData>();
  const [error, setError] = useState<string>();
  const [note, setNote] = useState<string>();
  // Backup (US9): the passwords live only in this form and are cleared after each use.
  const [pw, setPw] = useState("");
  const [pw2, setPw2] = useState("");
  const [file, setFile] = useState("");
  const [pwIn, setPwIn] = useState("");
  const [mode, setMode] = useState<"merge" | "replace">("merge");
  const [confirmReplace, setConfirmReplace] = useState(false);
  const [backupNote, setBackupNote] = useState<string>();
  const [backupBusy, setBackupBusy] = useState(false);

  useEffect(() => {
    api.getSettings().then(setSettings, (e) => setError(message(e)));
  }, []);

  const save = async (change: Partial<SettingsData>) => {
    setError(undefined);
    try {
      const saved = await api.setSettings(change);
      setSettings(saved);
      setLanguage(saved.language); // the tray follows through the GUI's status cache
    } catch (e) {
      setError(message(e));
    }
  };

  const exportLogs = async () => {
    setError(undefined);
    setNote(undefined);
    try {
      if (await api.saveTextFile(await api.exportLogs(), "customvpnclient-logs.txt")) setNote(t("settings.logsSaved"));
    } catch (e) {
      setError(message(e));
    }
  };

  const backupRun = async (action: () => Promise<string | undefined>) => {
    setError(undefined);
    setBackupNote(undefined);
    setBackupBusy(true);
    try {
      setBackupNote(await action());
    } catch (e) {
      setError(message(e));
    } finally {
      setBackupBusy(false);
    }
  };
  const exportBackup = () =>
    backupRun(async () => {
      if (!(await api.exportBackup(pw))) return undefined;
      setPw("");
      setPw2("");
      return t("settings.backupSaved");
    });
  const importBackup = () =>
    backupRun(async () => {
      setConfirmReplace(false);
      const n = await api.importBackup(pwIn, mode);
      setPwIn("");
      onChanged();
      return t("settings.backupDone", { profiles: n.profiles, policies: n.policies, lists: n.lists });
    });
  const pwShort = [...pw].length < 10;

  // invert: the switch shows the opposite of the stored flag ("Show notifications" = not muted).
  const toggle = (id: string, key: "startWithWindows" | "connectOnStart" | "keepRunning" | "muteNotifications", invert = false) =>
    settings && (
      <input
        id={id}
        type="checkbox"
        role="switch"
        className="switch"
        aria-describedby={`${id}-hint`}
        checked={settings[key] !== invert}
        onChange={(e) => void save({ [key]: e.target.checked !== invert })}
      />
    );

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

      <section className="set-group" aria-labelledby="set-start">
        <h2 id="set-start">{t("settings.startup")}</h2>
        <Row id="set-autostart" title={t("settings.startWithWindows")} hint={t("settings.startWithWindowsHint")} control={toggle("set-autostart", "startWithWindows")} />
        <Row id="set-connect" title={t("settings.connectOnStart")} hint={t("settings.connectOnStartHint")} control={toggle("set-connect", "connectOnStart")} />
        <Row id="set-keep" title={t("settings.keepRunning")} hint={t("settings.keepRunningHint")} control={toggle("set-keep", "keepRunning")} />
      </section>

      <section className="set-group" aria-labelledby="set-notify">
        <h2 id="set-notify">{t("settings.notifications")}</h2>
        <Row id="set-notes" title={t("settings.showNotifications")} hint={t("settings.showNotificationsHint")} control={toggle("set-notes", "muteNotifications", true)} />
      </section>

      <section className="set-group" aria-labelledby="set-language">
        <h2 id="set-language">{t("settings.language")}</h2>
        <Row
          id="set-lang"
          title={t("settings.displayLanguage")}
          hint={t("settings.languageHint")}
          control={
            settings && (
              <select id="set-lang" aria-describedby="set-lang-hint" value={settings.language} onChange={(e) => void save({ language: e.target.value as Language })}>
                <option value="system">{t("settings.langSystem")}</option>
                {/* Each language names itself, so it can be found from either one. */}
                <option value="en">English</option>
                <option value="ru">Русский</option>
              </select>
            )
          }
        />
      </section>

      <section className="set-group" aria-labelledby="set-backup">
        <h2 id="set-backup">{t("settings.backup")}</h2>
        <form
          className="set-row backup-row"
          onSubmit={(e) => {
            e.preventDefault();
            void exportBackup();
          }}
        >
          <div className="set-text">
            <span className="set-title">{t("settings.backupExport")}</span>
            <p>{t("settings.backupExportHint")}</p>
            <div className="backup-fields">
              <input type="password" autoComplete="new-password" aria-label={t("settings.backupPassword")} placeholder={t("settings.backupPassword")} value={pw} onChange={(e) => setPw(e.target.value)} />
              <input type="password" autoComplete="new-password" aria-label={t("settings.backupPassword2")} placeholder={t("settings.backupPassword2")} value={pw2} onChange={(e) => setPw2(e.target.value)} />
            </div>
            {pw2 && pw !== pw2 && <p className="field-error">{t("settings.backupMismatch")}</p>}
          </div>
          <button type="submit" className="secondary" disabled={backupBusy || pwShort || pw !== pw2}>
            {t("settings.backupSave")}
          </button>
        </form>
        <form
          className="set-row backup-row"
          onSubmit={(e) => {
            e.preventDefault();
            setBackupNote(undefined);
            if (mode === "replace") setConfirmReplace(true);
            else void importBackup();
          }}
        >
          <div className="set-text">
            <span className="set-title">{t("settings.backupImport")}</span>
            <p>{t("settings.backupImportHint")}</p>
            <div className="backup-fields">
              <button type="button" className="secondary" onClick={() => void api.pickBackup().then((f) => f && setFile(f), (e) => setError(message(e)))}>
                {t("settings.backupChoose")}
              </button>
              {file && <span className="backup-file">{file}</span>}
            </div>
            <div className="backup-fields">
              <input type="password" autoComplete="current-password" aria-label={t("settings.backupPasswordIn")} placeholder={t("settings.backupPasswordIn")} value={pwIn} onChange={(e) => setPwIn(e.target.value)} />
              <fieldset className="backup-mode">
                <legend className="sr-only">{t("settings.backupMode")}</legend>
                {(["merge", "replace"] as const).map((m) => (
                  <label key={m}>
                    <input type="radio" name="backup-mode" checked={mode === m} onChange={() => setMode(m)} />
                    {t(m === "merge" ? "settings.backupMerge" : "settings.backupReplace")}
                  </label>
                ))}
              </fieldset>
            </div>
            {confirmReplace && (
              <div className="row-confirm" role="alert">
                <span>{t("settings.backupConfirmReplace")}</span>
                <button type="button" onClick={() => void importBackup()}>
                  {t("settings.backupReplaceAll")}
                </button>
                <button type="button" className="link" autoFocus onClick={() => setConfirmReplace(false)}>
                  {t("common.cancel")}
                </button>
              </div>
            )}
          </div>
          <button type="submit" className="secondary" disabled={backupBusy || !file || !pwIn || confirmReplace}>
            {t("settings.backupRestore")}
          </button>
        </form>
        {backupNote && (
          <p className="screen-note" role="status">
            {backupNote}
          </p>
        )}
      </section>

      <section className="set-group" aria-labelledby="set-diag">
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
    </div>
  );
}
