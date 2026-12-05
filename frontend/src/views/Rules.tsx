import { useState } from "react";
import { api, message, type ImportResult, type RuleList } from "../api";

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
          Import…
        </button>
        <button
          id="replace-rules"
          className="secondary"
          disabled={busy}
          onClick={() => (list.rules.length > 0 ? setConfirmReplace(true) : void importFile("replace"))}
        >
          Replace from file…
        </button>
        <button className="secondary" disabled={busy || list.rules.length === 0} onClick={() => void exportFile()}>
          Export…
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
          <span>
            Replace all {list.rules.length} rules of “{list.name}” with the rules of a file? The current rules are removed.
          </span>
          <button onClick={() => void importFile("replace")}>Choose file and replace</button>
          {/* Focus starts on the safe choice. */}
          <button className="link" autoFocus onClick={cancelReplace}>
            Cancel
          </button>
        </div>
      )}
      {result && (
        <div className={result.errors.length ? "banner warn file-banner" : "banner done file-banner"} role="status">
          <span>
            Added {result.added}, skipped {result.skipped} duplicate{result.skipped === 1 ? "" : "s"}
            {result.errors.length > 0 && `, ${result.errors.length} invalid line${result.errors.length === 1 ? "" : "s"}:`}
            {result.errors.length > 0 && (
              <ul className="line-errors">
                {result.errors.slice(0, 50).map((e) => (
                  <li key={e.line}>
                    line {e.line}: {e.message}
                  </li>
                ))}
                {result.errors.length > 50 && <li>… and {result.errors.length - 50} more</li>}
              </ul>
            )}
          </span>
          <button className="link" onClick={() => setResult(undefined)}>
            Dismiss
          </button>
        </div>
      )}
    </>
  );
}
