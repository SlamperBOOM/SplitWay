import { useState } from "react";
import { api, message, type ImportResult, type Preset, type RuleList } from "../api";
import { language, t } from "../i18n";

/** A preset's name in the window's language. */
export const presetName = (p: Preset) => (language() === "ru" && p.nameRu) || p.name;

interface PresetProps {
  list: RuleList;
  which: "blacklist" | "whitelist"; // the list being edited: a preset made for the other mode works backwards here
  presets: Preset[];
  onApplied: (l: RuleList) => void;
  onError: (msg: string) => void;
}

/** The ready-made lists (US5): pick one to add its rules to this list. */
export function PresetTools({ list, which, presets, onApplied, onError }: PresetProps) {
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [done, setDone] = useState<string>();

  const apply = async (p: Preset) => {
    setBusy(true);
    setDone(undefined);
    try {
      const r = await api.applyPreset(list.id, p.id);
      onApplied(r.list);
      setDone(t("presets.applied", { name: presetName(p), added: r.added, skipped: r.skipped, removed: r.removed }));
      setOpen(false);
    } catch (e) {
      onError(message(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <button className="secondary" aria-expanded={open} aria-controls="preset-panel" onClick={() => setOpen(!open)}>
        {t("presets.button")}
      </button>
      {open && (
        <div
          className="preset-panel"
          id="preset-panel"
          role="region"
          aria-label={t("presets.title")}
          onKeyDown={(e) => {
            if (e.key === "Escape") setOpen(false);
          }}
        >
          <p className="muted">{t("presets.intro")}</p>
          {presets.length === 0 && <p>{t("presets.none")}</p>}
          <ul>
            {presets.map((p) => {
              const inList = list.rules.some((r) => r.source === p.id);
              const mode = t(p.mode === "blacklist" ? "mode.blacklist" : "mode.whitelist");
              return (
                <li key={p.id}>
                  <div className="preset-text">
                    <strong>{presetName(p)}</strong>
                    <span>{(language() === "ru" && p.descriptionRu) || p.description}</span>
                    <span className="muted">
                      {t("presets.meta", { rules: t("count.rules", { n: p.ruleCount }), version: p.version })}
                      {" · "}
                      {p.mode === which ? t("presets.forMode", { mode }) : <span className="preset-warn">{t("presets.modeWarning", { mode })}</span>}
                    </span>
                  </div>
                  <button disabled={busy} onClick={() => void apply(p)}>
                    {inList ? t("presets.reapply") : t("presets.apply")}
                  </button>
                </li>
              );
            })}
          </ul>
        </div>
      )}
      {done && (
        <div className="banner done file-banner" role="status">
          <span>{done}</span>
          <button className="link" onClick={() => setDone(undefined)}>
            {t("common.dismiss")}
          </button>
        </div>
      )}
    </>
  );
}

interface ToolsProps {
  list: RuleList;
  onImported: () => void;
  onError: (msg: string) => void;
}

/** Import from and export to a plain-text file (contracts/rules-text-format.md). */
export function RuleFileTools({ list, onImported, onError }: ToolsProps) {
  const [result, setResult] = useState<ImportResult>();
  const [busy, setBusy] = useState(false);
  const [confirmReplace, setConfirmReplace] = useState(false);

  const importFile = async (mode: "append" | "replace") => {
    setResult(undefined);
    setConfirmReplace(false);
    try {
      const content = await api.openTextFile();
      if (!content) return;
      setBusy(true);
      setResult(await api.importRules(list.id, content, mode));
      onImported();
    } catch (e) {
      onError(message(e));
    } finally {
      setBusy(false);
    }
  };

  const cancelReplace = () => {
    setConfirmReplace(false);
    requestAnimationFrame(() => document.getElementById("replace-rules")?.focus());
  };

  const exportFile = async () => {
    try {
      const content = await api.exportRules(list.id);
      await api.saveTextFile(content, `${list.name}.txt`);
    } catch (e) {
      onError(message(e));
    }
  };

  return (
    <>
      <div className="file-tools">
        <button className="secondary" disabled={busy} onClick={() => void importFile("append")}>
          {t("rules.import")}
        </button>
        <button
          id="replace-rules"
          className="secondary"
          disabled={busy}
          onClick={() => (list.rules.length > 0 ? setConfirmReplace(true) : void importFile("replace"))}
        >
          {t("rules.replace")}
        </button>
        <button className="secondary" disabled={busy || list.rules.length === 0} onClick={() => void exportFile()}>
          {t("rules.export")}
        </button>
      </div>
      {confirmReplace && (
        <div
          className="banner warn file-banner"
          role="alert"
          onKeyDown={(e) => {
            if (e.key === "Escape") cancelReplace();
          }}
        >
          <span>{t("rules.confirmReplace", { n: list.rules.length, name: list.name })}</span>
          <button onClick={() => void importFile("replace")}>{t("rules.chooseReplace")}</button>
          {/* Focus starts on the safe choice. */}
          <button className="link" autoFocus onClick={cancelReplace}>
            {t("common.cancel")}
          </button>
        </div>
      )}
      {result && (
        <div className={result.errors.length ? "banner warn file-banner" : "banner done file-banner"} role="status">
          <span>
            {t("rules.added", { added: result.added, duplicates: t("count.duplicates", { n: result.skipped }) })}
            {result.errors.length > 0 && t("rules.invalid", { n: result.errors.length })}
            {result.errors.length > 0 && (
              <ul className="line-errors">
                {result.errors.slice(0, 50).map((e) => (
                  <li key={e.line}>
                    {t("rules.line", { n: e.line, message: e.message })}
                  </li>
                ))}
                {result.errors.length > 50 && <li>{t("rules.more", { n: result.errors.length - 50 })}</li>}
              </ul>
            )}
          </span>
          <button className="link" onClick={() => setResult(undefined)}>
            {t("common.dismiss")}
          </button>
        </div>
      )}
    </>
  );
}
