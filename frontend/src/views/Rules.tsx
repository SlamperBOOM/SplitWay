import { useState } from "react";
import { api, message, type ImportResult, type PolicyMode, type Preset, type RuleList } from "../api";
import { language, t } from "../i18n";
import { Menu } from "./Menu";
import { Window } from "./Window";

/** A preset's name in the window's language. */
export const presetName = (p: Preset) => (language() === "ru" && p.nameRu) || p.name;

interface PresetProps {
  list: RuleList;
  which: PolicyMode; // the policy's type: a preset made for the other type works backwards here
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

/** Import pasted text or a plain-text file, and export a plain-text file. */
export function RuleFileTools({ list, onImported, onError }: ToolsProps) {
  const [result, setResult] = useState<ImportResult>();
  const [busy, setBusy] = useState(false);
  const [confirmReplace, setConfirmReplace] = useState(false);
  const [paste, setPaste] = useState<string>();
  const [pasteError, setPasteError] = useState<string>();

  const importText = async (mode: "append" | "replace", pasted?: string) => {
    setResult(undefined);
    setConfirmReplace(false);
    setPasteError(undefined);
    setBusy(true);
    try {
      const content = pasted ?? await api.openTextFile();
      if (!content) return;
      setResult(await api.importRules(list.id, content, mode));
      setPaste(undefined);
      onImported();
    } catch (e) {
      if (pasted === undefined) onError(message(e));
      else setPasteError(message(e));
    } finally {
      setBusy(false);
    }
  };

  const closeInput = () => {
    setConfirmReplace(false);
    setPaste(undefined);
    setPasteError(undefined);
    requestAnimationFrame(() => document.getElementById("rule-file")?.focus());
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
      <Menu
        id="rule-file"
        label={t("rules.file")}
        items={[
          { label: t("rules.paste"), disabled: busy || paste !== undefined, onSelect: () => { setConfirmReplace(false); setPaste(""); } },
          { label: t("rules.import"), disabled: busy || paste !== undefined, onSelect: () => void importText("append") },
          { label: t("rules.replace"), disabled: busy || paste !== undefined, onSelect: () => (list.rules.length > 0 ? setConfirmReplace(true) : void importText("replace")) },
          { label: t("rules.export"), disabled: busy || list.rules.length === 0, onSelect: () => void exportFile() },
        ]}
      />
      {paste !== undefined && (
        <Window title={t("rules.paste")} onClose={() => { if (!busy) closeInput(); }} foot={
          <>
            <span className="grow" />
            <button type="button" className="link" disabled={busy} onClick={closeInput}>{t("common.cancel")}</button>
            <button type="submit" form="rule-paste-form" disabled={busy || !paste.trim()}>{t("rules.pasteAdd")}</button>
          </>
        }>
          <form className="win-form" id="rule-paste-form" onSubmit={(e) => {
            e.preventDefault();
            if (!busy && paste.trim()) void importText("append", paste);
          }}>
            <label className="field">
              {t("rules.pasteLabel")}
              <textarea rows={5} value={paste} disabled={busy} onChange={(e) => setPaste(e.target.value)} />
            </label>
            {pasteError && <p className="banner error" role="alert">{pasteError}</p>}
          </form>
        </Window>
      )}
      {confirmReplace && (
        <div
          className="banner warn file-banner"
          role="alert"
          onKeyDown={(e) => {
            if (e.key === "Escape") closeInput();
          }}
        >
          <span>{t("rules.confirmReplace", { n: list.rules.length, name: list.name })}</span>
          <button onClick={() => void importText("replace")}>{t("rules.chooseReplace")}</button>
          {/* Focus starts on the safe choice. */}
          <button className="link" autoFocus onClick={closeInput}>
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
                  <li key={`${e.line}:${e.entry ?? 0}`}>
                    {e.entry ? t("rules.entry", { line: e.line, entry: e.entry, message: e.message }) : t("rules.line", { n: e.line, message: e.message })}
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
