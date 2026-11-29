import { useCallback, useEffect, useState } from "react";
import { RuleFileTools, TestTarget } from "./Rules";
import { api, message, on, type Applied, type Mode, type Policy as PolicyT, type Profile, type Rule, type RuleKind, type RuleList, type Status } from "../api";

interface Props {
  profiles: Profile[];
  status: Status;
  onProfilesChanged: () => void;
}

const kinds: { kind: RuleKind; label: string; placeholder: string }[] = [
  { kind: "domain", label: "Domain", placeholder: "example.com" },
  { kind: "domainWildcard", label: "Subdomains", placeholder: "*.example.com" },
  { kind: "ip", label: "IP address", placeholder: "203.0.113.7" },
  { kind: "cidr", label: "IP range", placeholder: "203.0.113.0/24" },
  { kind: "app", label: "Application", placeholder: "C:\\Program Files\\App\\app.exe" },
];
const kindLabel = (k: RuleKind) => kinds.find((x) => x.kind === k)?.label ?? k;

const modes: { mode: Mode; label: string; hint: string }[] = [
  { mode: "off", label: "Off", hint: "Everything goes through the VPN." },
  { mode: "blacklist", label: "Blacklist", hint: "Listed targets bypass the VPN; everything else uses it." },
  { mode: "whitelist", label: "Whitelist", hint: "Only listed targets use the VPN; everything else goes direct." },
];

type Which = "blacklist" | "whitelist";

export function Policy({ profiles, status, onProfilesChanged }: Props) {
  const [policies, setPolicies] = useState<PolicyT[]>([]);
  const [profileId, setProfileId] = useState<string>();
  const [policy, setPolicy] = useState<PolicyT>();
  const [which, setWhich] = useState<Which>("blacklist");
  const [list, setList] = useState<RuleList>();
  const [missing, setMissing] = useState<string[]>([]);
  const [kind, setKind] = useState<RuleKind>("domain");
  const [value, setValue] = useState("");
  const [comment, setComment] = useState("");
  const [error, setError] = useState<string>();
  const [note, setNote] = useState<string>();
  const [warning, setWarning] = useState<string>();

  // Follow the connected profile; otherwise the first one.
  const selected = profiles.find((p) => p.id === profileId) ?? profiles.find((p) => p.id === status.profileId) ?? profiles[0];
  const connected = status.state === "Connected" && status.profileId === selected?.id;

  useEffect(() => {
    void api.listPolicies().then(setPolicies).catch((e) => setError(message(e)));
  }, [policy?.id, policy?.name]);

  useEffect(() => {
    if (!selected) return;
    setError(undefined);
    api
      .getPolicy(selected.policyId)
      .then((p) => {
        setPolicy(p);
        setWhich(p.mode === "whitelist" ? "whitelist" : "blacklist");
      })
      .catch((e) => setError(message(e)));
  }, [selected?.policyId]);

  const listId = policy && (which === "blacklist" ? policy.blacklistListId : policy.whitelistListId);
  const loadList = useCallback(() => {
    if (!listId) return;
    api
      .getRuleList(listId)
      .then(setList)
      .catch((e) => setError(message(e)));
  }, [listId]);
  useEffect(loadList, [loadList]);

  // Profiles whose policy uses the shown list too: an edit applies to all of them (US4).
  const sharedWith = policies.filter((p) => p.id !== policy?.id && (p.blacklistListId === listId || p.whitelistListId === listId));

  const assignPolicy = async (value: string) => {
    if (!selected) return;
    setError(undefined);
    try {
      let id = value;
      if (value === "new" || value === "copy") {
        const name = window.prompt("Name of the new policy");
        if (!name?.trim()) return;
        id = (await api.createPolicy(name.trim(), value === "copy" ? selected.policyId : "")).id;
      }
      await api.setProfilePolicy(selected.id, id);
      setNote(connected ? "Reconnecting with the profile's new policy…" : undefined);
      onProfilesChanged();
    } catch (e) {
      setError(message(e));
    }
  };

  // Flag app rules whose executable is gone (renamed or uninstalled).
  useEffect(() => {
    const apps = list?.rules.filter((r) => r.kind === "app").map((r) => r.value) ?? [];
    if (apps.length === 0) setMissing([]);
    else void api.missingPaths(apps).then(setMissing);
  }, [list]);

  useEffect(() => {
    const offs = [
      on<Applied>("policy.applied", (a) => setNote(`Applied to the connection in ${a.durationMs} ms (${a.ruleCount} rules).`)),
      on<{ code: string; message: string }>("warning", (w) => setWarning(w.message)),
    ];
    return () => offs.forEach((off) => off());
  }, []);

  const savePolicy = useCallback(
    async (p: PolicyT) => {
      setError(undefined);
      setNote(connected ? "Reconnecting to apply the change…" : undefined);
      try {
        setPolicy(await api.savePolicy(p));
        setWarning(undefined);
      } catch (e) {
        setError(message(e));
      }
    },
    [connected],
  );

  const saveRules = async (rules: Rule[]) => {
    if (!list) return false;
    setError(undefined);
    setNote(undefined);
    try {
      setList(await api.saveRuleList({ ...list, rules }));
      setWarning(undefined);
      return true;
    } catch (e) {
      setError(message(e));
      return false;
    }
  };

  if (!selected) return null;
  const meta = kinds.find((k) => k.kind === kind)!;

  return (
    <section className="policy">
      <div className="policy-head">
        <h2>Split tunneling</h2>
        {profiles.length > 1 && (
          <label className="toggle">
            Profile
            <select value={selected.id} onChange={(e) => setProfileId(e.target.value)}>
              {profiles.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
          </label>
        )}
      </div>
      {policy && (
        <>
          <label className="toggle">
            Policy
            <select aria-label="Policy of this profile" value={policy.id} onChange={(e) => void assignPolicy(e.target.value)}>
              {policies.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
              <option value="new">New policy with empty lists…</option>
              <option value="copy">New policy sharing these lists…</option>
            </select>
          </label>
          <p className="muted">
            Used by {profiles.filter((p) => p.policyId === policy.id).map((p) => p.name).join(", ")}. Mode and local-network changes reconnect an active connection; rule edits apply live.
          </p>
          <fieldset className="modes">
            <legend className="sr-only">Mode</legend>
            {modes.map((m) => (
              <label key={m.mode} className={policy.mode === m.mode ? "mode on" : "mode"} title={m.hint}>
                <input type="radio" name="mode" value={m.mode} checked={policy.mode === m.mode} onChange={() => void savePolicy({ ...policy, mode: m.mode })} />
                <span>{m.label}</span>
                <small className="muted">{m.hint}</small>
              </label>
            ))}
          </fieldset>
          <label className="toggle">
            <input type="checkbox" checked={policy.allowLocalNetwork} onChange={(e) => void savePolicy({ ...policy, allowLocalNetwork: e.target.checked })} />
            Keep the local network (printers, NAS, router) reachable
          </label>

          <div className="tabs" role="tablist">
            {(["blacklist", "whitelist"] as Which[]).map((w) => (
              <button key={w} role="tab" aria-selected={which === w} className={which === w ? "tab on" : "tab"} onClick={() => setWhich(w)}>
                {w === "blacklist" ? "Blacklist rules" : "Whitelist rules"}
                {policy.mode === w && <span className="tag">active</span>}
              </button>
            ))}
          </div>

          {list && (
            <>
              <RuleFileTools list={list} onImported={loadList} onError={setError} />
              {sharedWith.length > 0 && <p className="muted small">This list is shared with the policy {sharedWith.map((p) => `“${p.name}”`).join(", ")}: edits apply there too.</p>}
              {list.rules.length === 0 && which === "whitelist" && policy.mode === "whitelist" ? (
                <div className="banner warn" role="status">
                  <span>The whitelist is empty: no traffic uses the VPN until you add rules.</span>
                </div>
              ) : list.rules.length === 0 ? (
                <p className="muted">No rules in this list.</p>
              ) : (
                <ul className="rules">
                  {list.rules.map((r, i) => (
                    <li key={`${r.kind}:${r.value}`}>
                      <span className="tag">{kindLabel(r.kind)}</span>
                      <code className="value">{r.value}</code>
                      {missing.includes(r.value) && (
                        <span className="warn-icon" role="img" aria-label="File not found" title="This program no longer exists at this path.">
                          ⚠
                        </span>
                      )}
                      {r.comment && <span className="muted">{r.comment}</span>}
                      <button className="link danger" aria-label={`Remove ${r.value}`} onClick={() => void saveRules(list.rules.filter((_, j) => j !== i))}>
                        Remove
                      </button>
                    </li>
                  ))}
                </ul>
              )}
              <form
                className="add-rule"
                onSubmit={(e) => {
                  e.preventDefault();
                  void saveRules([...list.rules, { kind, value: value.trim(), comment: comment.trim() || undefined }]).then((ok) => {
                    if (ok) {
                      setValue("");
                      setComment("");
                    }
                  });
                }}
              >
                <select aria-label="Rule type" value={kind} onChange={(e) => setKind(e.target.value as RuleKind)}>
                  {kinds.map((k) => (
                    <option key={k.kind} value={k.kind}>
                      {k.label}
                    </option>
                  ))}
                </select>
                <input aria-label="Target" className="grow" placeholder={meta.placeholder} value={value} onChange={(e) => setValue(e.target.value)} />
                {kind === "app" && (
                  <button
                    type="button"
                    className="secondary"
                    onClick={() =>
                      void api
                        .pickExecutable()
                        .then((p) => p && setValue(p))
                        .catch((e) => setError(message(e)))
                    }
                  >
                    Browse…
                  </button>
                )}
                <input aria-label="Comment" placeholder="Comment (optional)" maxLength={200} value={comment} onChange={(e) => setComment(e.target.value)} />
                <button type="submit" disabled={!value.trim()}>
                  Add
                </button>
              </form>
              {kind === "app" && (
                <p className="muted small">
                  An application rule also covers every program in the same folder and its subfolders, but not programs it starts from elsewhere, such as system tools. A program directly in a top-level folder or under Windows is matched alone.
                </p>
              )}
              {(kind === "domain" || kind === "domainWildcard") && (
                <p className="muted small">Domain rules work by the addresses the name resolves to; other sites on the same address follow the same rule.</p>
              )}
            </>
          )}
          <TestTarget profileId={selected.id} />
        </>
      )}
      {note && <p className="muted small">{note}</p>}
      {warning && (
        <div className="banner warn" role="status">
          <span>{warning}</span>
          <button className="link" onClick={() => setWarning(undefined)}>
            Dismiss
          </button>
        </div>
      )}
      {error && (
        <div className="banner error" role="alert">
          <span>{error}</span>
          <button className="link" onClick={() => setError(undefined)}>
            Dismiss
          </button>
        </div>
      )}
    </section>
  );
}
