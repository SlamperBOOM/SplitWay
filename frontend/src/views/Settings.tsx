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

export function Settings() {
  const [settings, setSettings] = useState<SettingsData>();
  const [error, setError] = useState<string>();
  const [note, setNote] = useState<string>();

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
