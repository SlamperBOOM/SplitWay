import { useCallback, useEffect, useMemo, useRef, useState, type KeyboardEvent } from "react";
import { RuleFileTools } from "./Rules";
import { ModePlan } from "./ModePlan";
import { api, message, on, type Applied, type Mode, type Policy as PolicyT, type Profile, type Rule, type RuleKind, type RuleList, type Status } from "../api";

interface Props {
  profiles: Profile[];
  status: Status;
  onProfilesChanged: () => void;
  onOpenStatus: () => void;
}

const kinds: { kind: RuleKind; label: string; placeholder: string }[] = [
  { kind: "domain", label: "Domain", placeholder: "example.com" },
  { kind: "domainWildcard", label: "Subdomains", placeholder: "*.example.com" },
  { kind: "ip", label: "IP address", placeholder: "203.0.113.7" },
  { kind: "cidr", label: "IP range", placeholder: "203.0.113.0/24" },
  {
    kind: "app",
    label: "Application",
    placeholder: "C:\\Program Files\\App\\app.exe",
  },
];
const kindLabel = (k: RuleKind) => kinds.find((x) => x.kind === k)?.label ?? k;

const modes: { mode: Mode; label: string; hint: string }[] = [
  { mode: "off", label: "Off", hint: "Everything goes through the VPN." },
  {
    mode: "blacklist",
    label: "Blacklist",
    hint: "Listed targets go direct; everything else uses the VPN.",
  },
  {
    mode: "whitelist",
    label: "Whitelist",
    hint: "Only listed targets use the VPN; everything else goes direct.",
  },
];

type Which = "blacklist" | "whitelist";
const ruleKey = (r: Rule) => `${r.kind}:${r.value}`;
const ROW_CAP = 300; // rows rendered before "Show all"

export function Policy({ profiles, status, onProfilesChanged, onOpenStatus }: Props) {
  const [policies, setPolicies] = useState<PolicyT[]>([]);
  const [profileId, setProfileId] = useState<string>();
  const [policy, setPolicy] = useState<PolicyT>();
  const [which, setWhich] = useState<Which>("blacklist");
  const [list, setList] = useState<RuleList>();
  const [modeList, setModeList] = useState<RuleList>(); // the list the mode uses, for the plan
  const [missing, setMissing] = useState<string[]>([]);
  const [kind, setKind] = useState<RuleKind>("domain");
  const [value, setValue] = useState("");
  const [comment, setComment] = useState("");
  const [query, setQuery] = useState("");
  const [creating, setCreating] = useState<"new" | "copy">();
  const [newName, setNewName] = useState("");
  const [error, setError] = useState<string>();
  const [note, setNote] = useState<string>();
  const [warning, setWarning] = useState<string>();
  const levers = useRef<(HTMLButtonElement | null)[]>([]);
  // The table header sticks right under the toolbar, whose height changes with banners and hints.
  const barRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const bar = barRef.current;
    if (!bar) return;
    const ro = new ResizeObserver(() => bar.parentElement?.style.setProperty("--bar-h", `${bar.offsetHeight}px`));
    ro.observe(bar);
    return () => ro.disconnect();
  }, [!!list]); // the bar mounts with the list

  // Follow the connected profile; otherwise the first one.
  const selected = profiles.find((p) => p.id === profileId) ?? profiles.find((p) => p.id === status.profileId) ?? profiles[0];
  const connected = status.state === "Connected" && status.profileId === selected?.id;

  useEffect(() => {
    void api
      .listPolicies()
      .then(setPolicies)
      .catch((e) => setError(message(e)));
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

  // The plan shows the list the mode uses, which may not be the one being edited.
  const modeListId = policy && (policy.mode === "whitelist" ? policy.whitelistListId : policy.blacklistListId);
  useEffect(() => {
    if (!modeListId) return;
    if (list?.id === modeListId) setModeList(list);
    else void api.getRuleList(modeListId).then(setModeList, () => setModeList(undefined));
  }, [modeListId, list]);

  // Profiles whose policy uses the shown list too: an edit applies to all of them (US4).
  const sharedWith = policies.filter((p) => p.id !== policy?.id && (p.blacklistListId === listId || p.whitelistListId === listId));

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

  const shown = useMemo(() => {
    const q = query.trim().toLowerCase();
    const rules = list?.rules ?? [];
    return q
      ? rules.filter((r) => r.value.toLowerCase().includes(q) || r.comment?.toLowerCase().includes(q) || kindLabel(r.kind).toLowerCase().includes(q))
      : rules;
  }, [list, query]);
  // A list of thousands renders its first rows; the rest on request (search narrows it anyway).
  const [showAll, setShowAll] = useState(false);
  useEffect(() => setShowAll(false), [list?.id, query]);
  const rows = showAll ? shown : shown.slice(0, ROW_CAP);

  const assignPolicy = async (id: string) => {
    if (!selected) return;
    setError(undefined);
    try {
      await api.setProfilePolicy(selected.id, id);
      setNote(connected ? "Reconnecting with the profile's new policy…" : undefined);
      onProfilesChanged();
    } catch (e) {
      setError(message(e));
    }
  };

  // The form sits under the policy select that opened it; focus goes back there when it closes.
  const closeCreate = () => {
    setCreating(undefined);
    requestAnimationFrame(() => document.getElementById("policy-select")?.focus());
  };

  const createPolicy = async () => {
    if (!selected || !creating || !newName.trim()) return;
    setError(undefined);
    try {
      const p = await api.createPolicy(newName.trim(), creating === "copy" ? selected.policyId : "");
      closeCreate();
      setNewName("");
      await assignPolicy(p.id);
    } catch (e) {
      setError(message(e));
    }
  };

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

  // Levers are one radio group: arrow keys move and throw, as native radios do.
  const leverKeys = (e: KeyboardEvent, i: number) => {
    if (!policy) return;
    const to = e.key === "ArrowDown" || e.key === "ArrowRight" ? i + 1 : e.key === "ArrowUp" || e.key === "ArrowLeft" ? i - 1 : -9;
    if (to === -9) return;
    e.preventDefault();
    const next = (to + modes.length) % modes.length;
    levers.current[next]?.focus();
    const mode = modes[next].mode;
    if (mode !== "off") setWhich(mode);
    void savePolicy({ ...policy, mode });
  };

  if (!selected) return null;
  const meta = kinds.find((k) => k.kind === kind)!;
  const usedBy = policy ? profiles.filter((p) => p.policyId === policy.id).map((p) => p.name) : [];

  return (
    <div className="screen rules-screen">
      <div className="screen-head">
        <div className="screen-title">
          <h1>Rules</h1>
          {policy && (
            <div className="policy-line">
              <label htmlFor="policy-select">Policy</label>
              <select
                id="policy-select"
                value={policy.id}
                onChange={(e) => {
                  const v = e.target.value;
                  if (v === "new" || v === "copy") setCreating(v);
                  else void assignPolicy(v);
                }}
              >
                {policies.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name}
                  </option>
                ))}
                <option value="new">New policy with empty lists…</option>
                <option value="copy">New policy sharing these lists…</option>
              </select>
              <span className="muted" title={usedBy.join(", ")}>
                Used by {usedBy.join(", ")}
              </span>
            </div>
          )}
        </div>
        {profiles.length > 1 && (
          <div className="head-field">
            <label htmlFor="rules-profile">Profile</label>
            <select id="rules-profile" value={selected.id} onChange={(e) => setProfileId(e.target.value)}>
              {profiles.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
          </div>
        )}
      </div>

      {creating && (
        <form
          className="banner inline-form"
          onSubmit={(e) => {
            e.preventDefault();
            void createPolicy();
          }}
          onKeyDown={(e) => {
            if (e.key === "Escape") closeCreate();
          }}
        >
          <label htmlFor="new-policy">{creating === "copy" ? "New policy sharing these lists" : "New policy with empty lists"}</label>
          <input id="new-policy" value={newName} maxLength={64} placeholder="Name" onChange={(e) => setNewName(e.target.value)} autoFocus />
          <button type="submit" disabled={!newName.trim()}>
            Create
          </button>
          <button type="button" className="link" onClick={closeCreate}>
            Cancel
          </button>
        </form>
      )}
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

      {policy && (
        <>
          <div className="mode-sheet">
            <div className="mode-left">
              <ModePlan mode={policy.mode} ruleCount={modeList?.rules.length ?? 0} listName={modeList?.name ?? ""} localNetwork={policy.allowLocalNetwork} />
              <label className="check-line">
                <input
                  type="checkbox"
                  checked={policy.allowLocalNetwork}
                  onChange={(e) =>
                    void savePolicy({
                      ...policy,
                      allowLocalNetwork: e.target.checked,
                    })
                  }
                />
                Keep the local network (printers, NAS, router) reachable
              </label>
              {/* One fixed slot for the apply notes, so the plan and levers never move under the cursor. */}
              <p className={note ? "plan-note now" : "plan-note"} role="status">
                {note ?? "Mode and local-network changes reconnect an active connection; rule edits apply live."}
              </p>
            </div>
            <div className="levers" role="radiogroup" aria-label="Mode">
              {modes.map((m, i) => {
                const on = policy.mode === m.mode;
                return (
                  <button
                    key={m.mode}
                    ref={(el) => {
                      levers.current[i] = el;
                    }}
                    role="radio"
                    aria-checked={on}
                    tabIndex={on ? 0 : -1}
                    className={on ? "lever on" : "lever"}
                    onClick={() => {
                      if (on) return;
                      // Show the list the new mode uses.
                      if (m.mode !== "off") setWhich(m.mode);
                      void savePolicy({ ...policy, mode: m.mode });
                    }}
                    onKeyDown={(e) => leverKeys(e, i)}
                  >
                    <span className="lever-n" aria-hidden="true">
                      {i + 1}
                    </span>
                    <span className="lever-label">{m.label}</span>
                    <span className="lever-hint">{m.hint}</span>
                  </button>
                );
              })}
            </div>
          </div>

          <div
            className="list-tabs"
            role="tablist"
            aria-label="Rule lists"
            onKeyDown={(e) => {
              // Two tabs: any arrow key moves to the other one (WAI-ARIA tabs, automatic activation).
              if (!["ArrowLeft", "ArrowRight", "Home", "End"].includes(e.key)) return;
              e.preventDefault();
              const next: Which = e.key === "Home" ? "blacklist" : e.key === "End" ? "whitelist" : which === "blacklist" ? "whitelist" : "blacklist";
              setWhich(next);
              document.getElementById(`list-tab-${next}`)?.focus();
            }}
          >
            {(["blacklist", "whitelist"] as Which[]).map((w) => (
              <button
                key={w}
                id={`list-tab-${w}`}
                role="tab"
                aria-selected={which === w}
                aria-controls="rule-panel"
                tabIndex={which === w ? 0 : -1}
                className="list-tab"
                onClick={() => setWhich(w)}
              >
                {w === "blacklist" ? "Blacklist rules" : "Whitelist rules"}
                {policy.mode === w && <span className="in-use">in use</span>}
              </button>
            ))}
          </div>

          {list && (
            <div className="rule-sheet" role="tabpanel" id="rule-panel" aria-labelledby={`list-tab-${which}`}>
              <div className="rule-bar" ref={barRef}>
                <div className="rule-tools">
                  <div className="rule-search">
                    <input
                      type="search"
                      aria-label="Search rules"
                      placeholder={`Search ${list.rules.length} ${list.rules.length === 1 ? "rule" : "rules"}`}
                      value={query}
                      onChange={(e) => setQuery(e.target.value)}
                    />
                    <span className="count" aria-live="polite">
                      {query.trim() ? `${shown.length} of ${list.rules.length}` : `${list.rules.length} ${list.rules.length === 1 ? "rule" : "rules"}`}
                    </span>
                    {sharedWith.length > 0 && (
                      <span className="shared" title={`Edits apply to the policy ${sharedWith.map((p) => `“${p.name}”`).join(", ")} too.`}>
                        Shared with {sharedWith.map((p) => `“${p.name}”`).join(", ")}
                      </span>
                    )}
                  </div>
                  <RuleFileTools list={list} onImported={loadList} onError={setError} />
                </div>
                <form
                  className="add-rule"
                  onSubmit={(e) => {
                    e.preventDefault();
                    void saveRules([
                      ...list.rules,
                      {
                        kind,
                        value: value.trim(),
                        comment: comment.trim() || undefined,
                      },
                    ]).then((ok) => {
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
                  <input
                    aria-label="Target"
                    aria-describedby={kind === "app" || kind === "domain" || kind === "domainWildcard" ? "kind-hint" : undefined}
                    className="grow"
                    placeholder={meta.placeholder}
                    value={value}
                    onChange={(e) => setValue(e.target.value)}
                  />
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
                  <input
                    aria-label="Comment"
                    className="comment"
                    placeholder="Comment (optional)"
                    maxLength={200}
                    value={comment}
                    onChange={(e) => setComment(e.target.value)}
                  />
                  <button type="submit" disabled={!value.trim()}>
                    Add
                  </button>
                </form>
                {/* Shown while the add row has focus; the target field reads it as its description. */}
                {kind === "app" ? (
                  <p className="rule-hint" id="kind-hint">
                    An application rule also covers every program in the same folder and its subfolders, but not programs it starts from elsewhere, such as
                    system tools. A program directly in a top-level folder or under Windows is matched alone.
                  </p>
                ) : kind === "domain" || kind === "domainWildcard" ? (
                  <p className="rule-hint" id="kind-hint">
                    Domain rules work by the addresses the name resolves to; other sites on the same address follow the same rule.
                  </p>
                ) : null}
              </div>

              {list.rules.length === 0 && which === "whitelist" && policy.mode === "whitelist" ? (
                <div className="banner warn" role="status">
                  <span>The whitelist is empty: no traffic uses the VPN until you add rules.</span>
                </div>
              ) : list.rules.length === 0 ? (
                <p className="rule-empty">No rules in this list yet. Add one above or import a text file.</p>
              ) : shown.length === 0 ? (
                <p className="rule-empty">No rules match “{query.trim()}”.</p>
              ) : (
                <table className="rule-table">
                  <thead>
                    <tr>
                      <th scope="col">Type</th>
                      <th scope="col">Target</th>
                      <th scope="col">Comment</th>
                      <th scope="col">
                        <span className="sr-only">Actions</span>
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {rows.map((r) => (
                      <tr key={ruleKey(r)}>
                        <td className="r-kind">{kindLabel(r.kind)}</td>
                        <td className="r-value">
                          {r.value}
                          {missing.includes(r.value) && (
                            <span className="r-missing" title="This program no longer exists at this path.">
                              <svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true">
                                <path d="M8 1.5 15 14H1z" />
                                <path d="M8 6v4M8 11.5v1" />
                              </svg>
                              File not found
                            </span>
                          )}
                        </td>
                        <td className="r-comment">{r.comment}</td>
                        <td className="r-act">
                          <button
                            className="link quiet"
                            aria-label={`Remove ${r.value}`}
                            onClick={() => void saveRules(list.rules.filter((x) => ruleKey(x) !== ruleKey(r)))}
                          >
                            Remove
                          </button>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              )}
              {rows.length < shown.length && (
                <p className="rule-more">
                  Showing the first {ROW_CAP} of {shown.length} rules.{" "}
                  <button
                    type="button"
                    className="link"
                    onClick={() => {
                      setShowAll(true);
                      // The button goes away: hand focus to the first row it revealed.
                      requestAnimationFrame(() => document.querySelector<HTMLElement>(`.rule-table tbody tr:nth-child(${ROW_CAP + 1}) button`)?.focus());
                    }}
                  >
                    Show all
                  </button>
                </p>
              )}
            </div>
          )}
          <p className="screen-foot">
            To see where a site, IP address or app goes with these rules, check it on Status.{" "}
            <button className="link" onClick={onOpenStatus}>
              Open Status
            </button>
          </p>
        </>
      )}
    </div>
  );
}
