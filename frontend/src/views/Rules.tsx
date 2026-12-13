import { useCallback, useEffect, useRef, useState } from "react";
import { api, listConflict, message, type ImportResult, type PolicyMode, type Preset, type PresetBatchPreview, type PresetUpdates, type RuleList } from "../api";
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
  onReload: () => void;
  onError: (msg: string) => void;
}

/** The ready-made lists (US5): pick one to add its rules to this list. */
export function PresetTools({ list, which, presets, onApplied, onReload, onError }: PresetProps) {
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
      setOpen(false);
      if (listConflict(e)) onReload();
      onError(message(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <button type="button" className="secondary" aria-haspopup="dialog" aria-expanded={open} onClick={() => setOpen(true)}>
        {t("presets.button")}
      </button>
      {open && (
        <Window title={t("presets.title")} width={610} onClose={() => { if (!busy) setOpen(false); }}
          foot={<>
            <span className="grow" />
            <button type="button" className="link" autoFocus disabled={busy} onClick={() => setOpen(false)}>{t("common.cancel")}</button>
          </>}>
          <div className="preset-panel">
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
                    {inList ? <span className="muted">{t("presets.attached")}</span>
                      : <button disabled={busy} onClick={() => void apply(p)}>{t("presets.apply")}</button>}
                  </li>
                );
              })}
            </ul>
          </div>
        </Window>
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

// Keep catalog state when switching between the catalog and the policy editor.
export function usePresetCatalog(visible: boolean, setPresets: (presets: Preset[]) => void) {
  const [updates, setUpdates] = useState<PresetUpdates>();
  const [checking, setChecking] = useState(false);
  const request = useRef(0);
  const check = useCallback(async (manual: boolean) => {
    const id = ++request.current;
    setChecking(true);
    try {
      const result = await (manual ? api.checkPresetUpdatesNow() : api.checkPresetUpdates());
      if (id === request.current) setUpdates(result);
    } catch {
      if (id === request.current) setUpdates({ checked: false, failed: true, published: null, available: null });
    } finally {
      if (id === request.current) setChecking(false);
    }
  }, []);

  useEffect(() => {
    if (!visible) return;
    void check(false);
    return () => { request.current++; };
  }, [visible, check]);

  const onSaved = async (id: string) => {
    setPresets(await api.listPresets());
    setUpdates((previous) => {
      if (!previous?.available) return previous;
      const available = { ...previous.available };
      delete available[id];
      return { ...previous, available };
    });
  };

  // An older published version still counts. A failed index cannot establish retirement.
  const published = updates?.checked && !updates.indexFailed && Array.isArray(updates.published)
    ? new Set(updates.published) : undefined;
  return { updates, published, checking, onSaved, onCheck: () => void check(true) };
}

export function PresetCatalog({ presets, updates, published, checking, onCheck, visible, attached, onSaved, onApplied }: {
  presets: Preset[];
  updates?: PresetUpdates;
  published?: Set<string>;
  checking: boolean;
  onCheck: () => void;
  visible: boolean;
  attached: Set<string>;
  onSaved: (id: string) => Promise<void>;
  onApplied: () => Promise<void>;
}) {
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState<string>();
  const [error, setError] = useState<string>();
  const [dialog, setDialog] = useState<{ preset: Preset; preview: PresetBatchPreview }>();
  const [stale, setStale] = useState(false);
  const [pending, setPending] = useState<Record<string, PresetBatchPreview>>({});
  const [reading, setReading] = useState(false);

  // The local service computes the diffs once, independently of any GitHub check.
  useEffect(() => {
    if (!visible) return;
    if (!attached.size) {
      setPending({});
      setReading(false);
      return;
    }
    let active = true;
    setReading(true);
    void api.pendingPresetPolicies().then(
      (previews) => { if (active) setPending(previews); },
      (e) => { if (active) { setPending({}); setError(message(e)); } },
    ).finally(() => { if (active) setReading(false); });
    return () => { active = false; };
  }, [visible, attached]);

  const remember = (id: string, preview?: PresetBatchPreview) => {
    setPending((previous) => {
      const next = { ...previous };
      if (preview?.policies.length) next[id] = preview;
      else delete next[id];
      return next;
    });
  };
  const deferred = presets.filter((p) => pending[p.id]?.policies?.length);
  const available = published && !checking ? updates?.available : null;
  const count = Object.keys(available ?? {}).length;
  // A newer build can omit a preset entirely while its rules remain in local policies.
  const missing = published ? [...attached].filter((id) => !published.has(id) && !presets.some((p) => p.id === id)) : [];
  const status = checking ? t("presets.checking")
    : updates?.failed ? t(updates.rejected?.length ? "presets.filesFailed" : "presets.checkFailed")
    : !updates?.checked ? t("presets.checkOff")
    : count ? t("presets.availableCount", { n: count }) : t("presets.current");
  const closePreview = () => {
    if (busy || !dialog) return;
    const id = dialog.preset.id;
    setDialog(undefined);
    setError(undefined);
    requestAnimationFrame(() => (document.getElementById(`pending-${id}`) ?? document.getElementById("preset-catalog-title"))?.focus());
  };

  const saveUpdate = async (preset: Preset, version: string) => {
    setBusy(true);
    setNotice(undefined);
    setError(undefined);
    setStale(false);
    try {
      await api.savePresetUpdate(preset.id, version);
      remember(preset.id);
      await onSaved(preset.id);
      setNotice(t("presets.catalogSaved", { name: presetName(preset), version }));
      const preview = await api.previewPresetPolicies(preset.id);
      remember(preset.id, preview);
      if (preview.policies.length) setDialog({ preset, preview });
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  };

  const confirm = async () => {
    if (!dialog || busy) return;
    setBusy(true);
    setError(undefined);
    try {
      await api.confirmPresetPolicies(dialog.preset.id, dialog.preview.revision);
      remember(dialog.preset.id);
      setDialog(undefined);
      await onApplied();
      document.getElementById("preset-catalog-title")?.focus();
      setNotice(t("presets.policiesUpdated"));
    } catch (e) {
      if (String(e).includes("PRESET_STALE:")) {
        try {
          const preview = await api.previewPresetPolicies(dialog.preset.id);
          remember(dialog.preset.id, preview);
          setDialog({ ...dialog, preview });
          setStale(true);
        } catch (refreshError) {
          setError(message(refreshError));
        }
      } else {
        setError(message(e));
      }
    } finally {
      setBusy(false);
    }
  };

  return (
    <section className="preset-panel" aria-label={t("presets.catalog")}>
      <div className="catalog-tools">
        <p id="catalog-hint" className="muted">{t("presets.catalogIntro")}</p>
        <button type="button" className="secondary" disabled={busy || checking || !!dialog} aria-describedby="catalog-hint"
          onClick={() => {
            setNotice(undefined);
            setError(undefined);
            onCheck();
          }}>
          {t("presets.checkAll")}
        </button>
      </div>
      {updates?.failed && !checking
        ? <p className="banner error" role="alert">{status}</p>
        : <p className="muted" role="status">{status}</p>}
      {notice && <p role="status">{notice}</p>}
      {error && !dialog && <p role="alert">{error}</p>}
      {presets.length === 0 && missing.length === 0 && <p>{t("presets.none")}</p>}
      <ul aria-busy={checking}>
        {presets.map((preset) => {
          const withdrawn = published && !published.has(preset.id);
          const rejected = !checking && updates?.rejected?.includes(preset.id);
          const version = withdrawn || rejected ? undefined : available?.[preset.id];
          return (
            <li key={preset.id}>
              <div className="preset-text">
                <strong>{presetName(preset)}</strong>
                <span>{(language() === "ru" && preset.descriptionRu) || preset.description}</span>
                <span className="muted">{t("presets.meta", { rules: t("count.rules", { n: preset.ruleCount }), version: preset.version })}</span>
                {withdrawn && <span className="preset-warn catalog-withdrawn">{t("presets.withdrawn")}</span>}
                {rejected && <span className="field-error">{t("presets.fileFailed")}</span>}
                {version && <span>{t("presets.availableVersion", { version })}</span>}
              </div>
              {version && (
                <button type="button" disabled={busy || reading} onClick={() => void saveUpdate(preset, version)}>
                  {t("presets.updateCatalog")}
                </button>
              )}
            </li>
          );
        })}
        {missing.map((id) => (
          <li key={id}>
            <div className="preset-text">
              <strong>{id}</strong>
              <span className="preset-warn catalog-withdrawn">{t("presets.withdrawn")}</span>
            </div>
          </li>
        ))}
      </ul>
      {deferred.length > 0 && (
        <section className="preset-pending" aria-labelledby="pending-title">
          <h2 id="pending-title">{t("presets.pendingTitle")}</h2>
          <ul>
            {deferred.map((preset) => (
              <li key={preset.id}>
                <div className="preset-text">
                  <strong>{presetName(preset)}</strong>
                  <span className="muted">{t("presets.batchVersion", { version: pending[preset.id].version })}</span>
                </div>
                <button id={`pending-${preset.id}`} type="button" className="secondary" aria-haspopup="dialog"
                  disabled={busy || reading} onClick={() => {
                    setError(undefined);
                    setStale(false);
                    setDialog({ preset, preview: pending[preset.id] });
                  }}>
                  {t("presets.resumePolicies")}
                </button>
              </li>
            ))}
          </ul>
        </section>
      )}
      {visible && dialog && (
        <Window title={t("presets.previewTitle", { name: presetName(dialog.preset) })} width={480}
          onClose={closePreview}
          foot={<>
            <span className="grow" />
            <button type="button" className="link" autoFocus disabled={busy} onClick={closePreview}>{t("common.cancel")}</button>
            {dialog.preview.policies.length > 0 && (
              <button type="button" disabled={busy} onClick={() => void confirm()}>{t("presets.confirmPolicies")}</button>
            )}
          </>}>
          <div className="win-form">
            <p>{t("presets.batchVersion", { version: dialog.preview.version })}</p>
            {dialog.preview.policies.length > 0 && <p className="muted">{t("presets.reviewHint")}</p>}
            {stale && <p role="status">{t("presets.policiesChanged")}</p>}
            {error && <p role="alert">{error}</p>}
            {dialog.preview.policies.length > 0 ? (
              <ul className="preset-preview">
                {dialog.preview.policies.map((policy, index) => (
                  <li key={index}>
                    <div className="preset-text">
                      <strong>{policy.name}</strong>
                      <span>{t("presets.previewCounts", {
                        added: t("count.rules", { n: policy.added }),
                        removed: t("count.rules", { n: policy.removed }),
                      })}</span>
                    </div>
                  </li>
                ))}
              </ul>
            ) : <p>{t("presets.policiesCurrent")}</p>}
          </div>
        </Window>
      )}
    </section>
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
      setResult(await api.importRules(list, content, mode));
      setPaste(undefined);
      onImported();
    } catch (e) {
      if (listConflict(e)) onImported();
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
