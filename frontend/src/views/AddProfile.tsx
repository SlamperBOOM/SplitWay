import { useRef, useState } from "react";
import { api, linux, message, type Profile, type Subscription } from "../api";
import { t } from "../i18n";
import { Window } from "./Window";

type Way = "file" | "text" | "sub";
const ways: Way[] = ["file", "text", "sub"];

interface Props {
  onClose: () => void;
  onImported: (p: Profile) => void;
  onSubscribed: (s: Subscription) => void;
}

/** "Add profile…": a file, a pasted link or config, or a provider's subscription (ui-task D1). */
export function AddProfile({ onClose, onImported, onSubscribed }: Props) {
  const [way, setWay] = useState<Way>("text");
  const [paste, setPaste] = useState("");
  const [url, setUrl] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const fileInput = useRef<HTMLInputElement>(null);

  const run = async (fn: () => Promise<void>) => {
    setError(undefined);
    setBusy(true);
    try {
      await fn();
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };
  const importText = (content: string, source: string) => run(async () => onImported(await api.importProfile(content, source)));
  const importFile = (f: File) =>
    f.size > 1024 * 1024 ? setError(t("profiles.tooLarge")) : void f.text().then((text) => importText(text, f.name), setError);

  const tabs = (
    <div
      className="list-tabs win-tabs"
      role="tablist"
      aria-label={t("add.ways")}
      onKeyDown={(e) => {
        const i = ways.indexOf(way);
        const to = { ArrowRight: i + 1, ArrowLeft: i - 1, Home: 0, End: ways.length - 1 }[e.key];
        if (to === undefined) return;
        e.preventDefault();
        const next = ways[(to + ways.length) % ways.length];
        setWay(next);
        setError(undefined);
        document.getElementById(`add-tab-${next}`)?.focus();
      }}
    >
      {ways.map((w) => (
        <button
          key={w}
          id={`add-tab-${w}`}
          type="button"
          role="tab"
          aria-selected={way === w}
          aria-controls="add-panel"
          tabIndex={way === w ? 0 : -1}
          className="list-tab"
          onClick={() => {
            setWay(w);
            setError(undefined);
          }}
        >
          {t(`add.${w}`)}
        </button>
      ))}
    </div>
  );

  const cancel = (
    <button type="button" className="link" onClick={onClose}>
      {t("common.cancel")}
    </button>
  );
  const foot =
    way === "text" ? (
      <>
        <button type="button" className="secondary" disabled={busy} onClick={() => void run(async () => onImported(await api.importClipboard()))}>
          {t("profiles.fromClipboard")}
        </button>
        <span className="grow" />
        {cancel}
        <button type="submit" form="add-form" disabled={busy || !paste.trim()}>
          {t("clip.import")}
        </button>
      </>
    ) : way === "sub" ? (
      <>
        <span className="grow" />
        {cancel}
        <button type="submit" form="add-form" disabled={busy || !url.trim()}>
          {busy ? t("subs.adding") : t("subs.add")}
        </button>
      </>
    ) : (
      <>
        <span className="grow" />
        {cancel}
      </>
    );

  return (
    <Window title={t("add.title")} onClose={onClose} width={560} tabs={tabs} foot={foot}>
      <form
        id="add-form"
        role="tabpanel"
        aria-labelledby={`add-tab-${way}`}
        className="add-panel"
        onSubmit={(e) => {
          e.preventDefault();
          if (way === "text") void importText(paste.trim(), "");
          if (way === "sub") void run(async () => onSubscribed(await api.addSubscription(url.trim())));
        }}
      >
        {way === "file" && (
          <div className="add-file">
            <button type="button" disabled={busy} onClick={() => fileInput.current?.click()}>
              {t("profiles.chooseFile")}
            </button>
            <p className="muted">{t("profiles.fileHint")}</p>
            <input
              ref={fileInput}
              type="file"
              accept=".conf,.ovpn,.vpn,.txt"
              hidden
              onChange={(e) => {
                const f = e.target.files?.[0];
                e.target.value = "";
                if (f) importFile(f);
              }}
            />
          </div>
        )}
        {way === "text" && (
          <>
            <textarea aria-label={t("profiles.pasteLabel")} placeholder={t("profiles.pastePlaceholder")} value={paste} spellCheck={linux ? false : undefined} onChange={(e) => setPaste(e.target.value)} rows={4} />
            <p className="muted win-hint">{t("add.keysStay")}</p>
          </>
        )}
        {way === "sub" && (
          <>
            <label className="field">
              {t("subs.url")}
              <input type="url" placeholder="https://" value={url} onChange={(e) => setUrl(e.target.value)} />
            </label>
            <p className="muted win-hint">{t("subs.hint")}</p>
          </>
        )}
        {error != null && (
          <div className="banner error" role="alert">
            <span>{message(error)}</span>
          </div>
        )}
      </form>
    </Window>
  );
}
