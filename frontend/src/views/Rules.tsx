import { useState } from "react";
import { api, message, type Explanation, type ImportResult, type RuleList } from "../api";

interface ToolsProps {
  list: RuleList;
  onImported: () => void;
  onError: (msg: string) => void;
}

/** Import from and export to a plain-text file (contracts/rules-text-format.md). */
export function RuleFileTools({ list, onImported, onError }: ToolsProps) {
  const [result, setResult] = useState<ImportResult>();
  const [busy, setBusy] = useState(false);

  const importFile = async (mode: "append" | "replace") => {
    setResult(undefined);
    try {
      const content = await api.openTextFile();
      if (!content) return;
      if (mode === "replace" && list.rules.length > 0 && !window.confirm(`Replace all ${list.rules.length} rules of “${list.name}” with the file's rules?`)) return;
      setBusy(true);
      setResult(await api.importRules(list.id, content, mode));
      onImported();
    } catch (e) {
      onError(message(e));
    } finally {
      setBusy(false);
    }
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
    <div className="file-tools">
      <button className="secondary" disabled={busy} onClick={() => void importFile("append")}>
        Import…
      </button>
      <button className="secondary" disabled={busy} onClick={() => void importFile("replace")}>
        Replace from file…
      </button>
      <button className="secondary" disabled={busy || list.rules.length === 0} onClick={() => void exportFile()}>
        Export…
      </button>
      {result && (
        <div className={result.errors.length ? "banner warn" : "banner"} role="status">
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
    </div>
  );
}

const targetKinds = [
  { kind: "domain", label: "Domain", placeholder: "example.com" },
  { kind: "ip", label: "IP address", placeholder: "203.0.113.7" },
  { kind: "app", label: "Application", placeholder: "C:\\Program Files\\App\\app.exe" },
] as const;

/** "Test a target": would this domain, IP, or application use the VPN, and why (FR-013). */
export function TestTarget({ profileId }: { profileId: string }) {
  const [kind, setKind] = useState<"domain" | "ip" | "app">("domain");
  const [value, setValue] = useState("");
  const [result, setResult] = useState<Explanation>();
  const [error, setError] = useState<string>();
  const meta = targetKinds.find((k) => k.kind === kind)!;

  const run = async () => {
    setError(undefined);
    setResult(undefined);
    try {
      setResult(await api.explain(profileId, kind, value.trim()));
    } catch (e) {
      setError(message(e));
    }
  };

  return (
    <div className="test-target">
      <h3>Test a target</h3>
      <form
        className="add-rule"
        onSubmit={(e) => {
          e.preventDefault();
          void run();
        }}
      >
        <select aria-label="Target type" value={kind} onChange={(e) => setKind(e.target.value as typeof kind)}>
          {targetKinds.map((k) => (
            <option key={k.kind} value={k.kind}>
              {k.label}
            </option>
          ))}
        </select>
        <input aria-label="Target to test" className="grow" placeholder={meta.placeholder} value={value} onChange={(e) => setValue(e.target.value)} />
        <button type="submit" disabled={!value.trim()}>
          Test
        </button>
      </form>
      {result && (
        <div className="explain" role="status">
          <p>
            <strong>{result.action === "tunnel" ? "Uses the VPN" : "Goes direct (bypasses the VPN)"}</strong>
            {result.matchedRule ? (
              <>
                {" "}
                because of the rule <code>{result.matchedRule.value}</code>
                {result.matchedRule.comment && <span className="muted"> ({result.matchedRule.comment})</span>}.
              </>
            ) : (
              " because no rule matches."
            )}
          </p>
          {kind === "domain" && <p className="muted small">Resolves to: {result.resolvedIPs?.length ? result.resolvedIPs.join(", ") : "no address (lookup failed)"}</p>}
          {result.sharedIPWarning && (
            <div className="banner warn">
              <span>{result.sharedIPWarning}</span>
            </div>
          )}
        </div>
      )}
      {error && (
        <div className="banner error" role="alert">
          <span>{error}</span>
        </div>
      )}
    </div>
  );
}
