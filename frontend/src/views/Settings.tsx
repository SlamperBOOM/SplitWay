import { useEffect, useState } from "react";
import { api, message, type Settings as SettingsData } from "../api";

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

  return (
    <section className="settings">
      <h2>Settings</h2>
      {settings && (
        <>
          <label className="toggle">
            <input type="checkbox" checked={settings.startWithWindows} onChange={(e) => void save({ startWithWindows: e.target.checked })} />
            Start with Windows
          </label>
          <label className="toggle">
            <input type="checkbox" checked={settings.connectOnStart} onChange={(e) => void save({ connectOnStart: e.target.checked })} />
            Connect the last used profile on start
          </label>
        </>
      )}
      <div className="actions">
        <button className="secondary" onClick={() => void exportLogs()}>
          Export logs…
        </button>
        {note && <span className="muted">{note}</span>}
      </div>
      {error && (
        <div className="banner error" role="alert">
          <span>{error}</span>
        </div>
      )}
    </section>
  );
}
