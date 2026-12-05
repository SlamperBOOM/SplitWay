import { useEffect, useState, type ReactNode } from "react";
import { api, message, type Settings as SettingsData } from "../api";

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
      setSettings(await api.setSettings(change));
    } catch (e) {
      setError(message(e));
    }
  };

  const exportLogs = async () => {
    setError(undefined);
    setNote(undefined);
    try {
      if (await api.saveTextFile(await api.exportLogs(), "customvpnclient-logs.txt")) setNote("Logs saved. Keys and passwords are removed from them.");
    } catch (e) {
      setError(message(e));
    }
  };

  const toggle = (id: string, key: keyof SettingsData) =>
    settings && (
      <input id={id} type="checkbox" role="switch" className="switch" aria-describedby={`${id}-hint`} checked={settings[key]} onChange={(e) => void save({ [key]: e.target.checked })} />
    );

  return (
    <div className="screen settings-screen">
      <div className="screen-head">
        <div className="screen-title">
          <h1>Settings</h1>
        </div>
      </div>
      {error && (
        <div className="banner error" role="alert">
          <span>{error}</span>
          <button className="link" onClick={() => setError(undefined)}>
            Dismiss
          </button>
        </div>
      )}

      <section className="set-group" aria-labelledby="set-start">
        <h2 id="set-start">Startup</h2>
        <Row id="set-autostart" title="Start with Windows" hint="Open in the tray when you sign in to Windows." control={toggle("set-autostart", "startWithWindows")} />
        <Row id="set-connect" title="Connect on start" hint="Connect the last used profile when the app starts." control={toggle("set-connect", "connectOnStart")} />
      </section>

      <section className="set-group" aria-labelledby="set-diag">
        <h2 id="set-diag">Diagnostics</h2>
        <Row
          id="set-logs"
          title="Logs"
          hint="Save the service and app logs to a text file to look into a problem. Keys and passwords are removed."
          control={
            <button id="set-logs" className="secondary" aria-describedby="set-logs-hint" onClick={() => void exportLogs()}>
              Export logs…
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
