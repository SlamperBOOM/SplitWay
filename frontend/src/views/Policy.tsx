import { useCallback, useEffect, useMemo, useRef, useState, type KeyboardEvent } from "react";
import { PresetTools, RuleFileTools, presetName } from "./Rules";
import { ModePlan } from "./ModePlan";
import { api, message, on, type Applied, type Mode, type Policy as PolicyT, type Preset, type Profile, type Rule, type RuleKind, type RuleList, type Status } from "../api";
import { errorText, t, type Key } from "../i18n";

interface Props {
  profiles: Profile[];
  status: Status;
  onProfilesChanged: () => void;
  onOpenStatus: () => void;
}

const kinds: { kind: RuleKind; placeholder: string }[] = [
  { kind: "domain", placeholder: "example.com" },
  { kind: "domainWildcard", placeholder: "*.example.com" },
  { kind: "ip", placeholder: "203.0.113.7" },
  { kind: "cidr", placeholder: "203.0.113.0/24" },
  { kind: "app", placeholder: "C:\\Program Files\\App\\app.exe" },
];
const kindLabel = (k: RuleKind) => t(`kind.${k}`);

const modes: { mode: Mode; label: Key; hint: Key }[] = [
  { mode: "off", label: "lever.off", hint: "lever.offHint" },
  { mode: "blacklist", label: "mode.blacklist", hint: "lever.blacklistHint" },
  { mode: "whitelist", label: "mode.whitelist", hint: "lever.whitelistHint" },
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
  const [presets, setPresets] = useState<Preset[]>([]);
  const [openPresets, setOpenPresets] = useState<string[]>([]); // preset groups shown expanded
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
    void api.listPresets().then(setPresets, (e) => setError(message(e)));
  }, []);

  useEffect(() => {
    const offs = [
      on<Applied>("policy.applied", (a) => setNote(t("policy.applied", { ms: a.durationMs, rules: t("count.rules", { n: a.ruleCount }) }))),
      on<{ code: string; message: string }>("warning", (w) => setWarning(errorText(w.code, w.message))),
    ];
    return () => offs.forEach((off) => off());
  }, []);

  const shown = useMemo(() => {
    const q = query.trim().toLowerCase();
    const rules = list?.rules ?? [];
    return q
      ? rules.filter((r) => r.value.toLowerCase().includes(q) || r.comment?.toLowerCase().includes(q) || kindLabel(r.kind).toLowerCase().includes(q))
      : rules.filter((r) => !r.source || openPresets.includes(r.source)); // a preset's rules stay folded until asked for
  }, [list, query, openPresets]);
  // The presets in the list and how many rules each added, in list order.
  const groups = useMemo(() => {
    const n = new Map<string, number>();
    for (const r of list?.rules ?? []) if (r.source) n.set(r.source, (n.get(r.source) ?? 0) + 1);
    return [...n].map(([id, count]) => {
      const p = presets.find((x) => x.id === id);
      return { id, count, name: p ? presetName(p) : id };
    });
  }, [list, presets]);
  // A list of thousands renders its first rows; the rest on request (search narrows it anyway).
  const [showAll, setShowAll] = useState(false);
  useEffect(() => setShowAll(false), [list?.id, query]);
  const rows = showAll ? shown : shown.slice(0, ROW_CAP);

  const assignPolicy = async (id: string) => {
    if (!selected) return;
    setError(undefined);
    try {
      await api.setProfilePolicy(selected.id, id);
      setNote(connected ? t("policy.reconnectNewPolicy") : undefined);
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
      setNote(connected ? t("policy.reconnectApply") : undefined);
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
          <h1>{t("tab.rules")}</h1>
          {policy && (
            <div className="policy-line">
              <label htmlFor="policy-select">{t("policy.policy")}</label>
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
                <option value="new">{t("policy.newEmptyOption")}</option>
                <option value="copy">{t("policy.newSharedOption")}</option>
              </select>
              <span className="muted" title={usedBy.join(", ")}>
                {t("policy.usedBy", { names: usedBy.join(", ") })}
              </span>
            </div>
          )}
        </div>
        {profiles.length > 1 && (
          <div className="head-field">
            <label htmlFor="rules-profile">{t("common.profile")}</label>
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
          <label htmlFor="new-policy">{creating === "copy" ? t("policy.newShared") : t("policy.newEmpty")}</label>
          <input id="new-policy" value={newName} maxLength={64} placeholder={t("policy.name")} onChange={(e) => setNewName(e.target.value)} autoFocus />
          <button type="submit" disabled={!newName.trim()}>
            {t("policy.create")}
          </button>
          <button type="button" className="link" onClick={closeCreate}>
            {t("common.cancel")}
          </button>
        </form>
      )}
      {warning && (
        <div className="banner warn" role="status">
          <span>{warning}</span>
          <button className="link" onClick={() => setWarning(undefined)}>
            {t("common.dismiss")}
          </button>
        </div>
      )}
      {error && (
        <div className="banner error" role="alert">
          <span>{error}</span>
          <button className="link" onClick={() => setError(undefined)}>
            {t("common.dismiss")}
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
                {t("policy.localNetwork")}
              </label>
              {/* One fixed slot for the apply notes, so the plan and levers never move under the cursor. */}
              <p className={note ? "plan-note now" : "plan-note"} role="status">
                {note ?? t("policy.planNote")}
              </p>
            </div>
            <div className="levers" role="radiogroup" aria-label={t("policy.mode")}>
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
                    <span className="lever-label">{t(m.label)}</span>
                    <span className="lever-hint">{t(m.hint)}</span>
                  </button>
                );
              })}
            </div>
          </div>

          <div
            className="list-tabs"
            role="tablist"
            aria-label={t("policy.ruleLists")}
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
                {w === "blacklist" ? t("policy.blacklistRules") : t("policy.whitelistRules")}
                {policy.mode === w && <span className="in-use">{t("policy.inUse")}</span>}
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
                      aria-label={t("policy.search")}
                      placeholder={t("policy.searchN", { n: list.rules.length })}
                      value={query}
                      onChange={(e) => setQuery(e.target.value)}
                    />
                    <span className="count" aria-live="polite">
                      {query.trim() ? t("policy.matchCount", { shown: shown.length, total: list.rules.length }) : t("count.rules", { n: list.rules.length })}
                    </span>
                    {sharedWith.length > 0 && (
                      <span className="shared" title={t("policy.sharedTitle", { names: sharedWith.map((p) => `“${p.name}”`).join(", ") })}>
                        {t("policy.sharedWith", { names: sharedWith.map((p) => `“${p.name}”`).join(", ") })}
                      </span>
                    )}
                  </div>
                  <RuleFileTools list={list} onImported={loadList} onError={setError} />
                  <PresetTools list={list} which={which} presets={presets} onApplied={setList} onError={setError} />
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
                  <select aria-label={t("policy.ruleType")} value={kind} onChange={(e) => setKind(e.target.value as RuleKind)}>
                    {kinds.map((k) => (
                      <option key={k.kind} value={k.kind}>
                        {kindLabel(k.kind)}
                      </option>
                    ))}
                  </select>
                  <input
                    aria-label={t("policy.target")}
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
                      {t("policy.browse")}
                    </button>
                  )}
                  <input
                    aria-label={t("policy.comment")}
                    className="comment"
                    placeholder={t("policy.commentPlaceholder")}
                    maxLength={200}
                    value={comment}
                    onChange={(e) => setComment(e.target.value)}
                  />
                  <button type="submit" disabled={!value.trim()}>
                    {t("policy.add")}
                  </button>
                </form>
                {/* Shown while the add row has focus; the target field reads it as its description. */}
                {kind === "app" ? (
                  <p className="rule-hint" id="kind-hint">
                    {t("policy.appHint")}
                  </p>
                ) : kind === "domain" || kind === "domainWildcard" ? (
                  <p className="rule-hint" id="kind-hint">
                    {t("policy.domainHint")}
                  </p>
                ) : null}
              </div>

              {list.rules.length === 0 && which === "whitelist" && policy.mode === "whitelist" ? (
                <div className="banner warn" role="status">
                  <span>{t("policy.whitelistEmpty")}</span>
                </div>
              ) : list.rules.length === 0 ? (
                <p className="rule-empty">{t("policy.noRules")}</p>
              ) : null}
              {list.rules.length > 0 && groups.length > 0 && !query.trim() && (
                <ul className="preset-groups">
                  {groups.map((g) => {
                    const open = openPresets.includes(g.id);
                    return (
                      <li key={g.id}>
                        <span className="preset-badge">{t("presets.badge")}</span>
                        <span className="grow">{t("presets.inList", { rules: t("count.rules", { n: g.count }), name: g.name })}</span>
                        <button className="link" aria-expanded={open} onClick={() => setOpenPresets(open ? openPresets.filter((x) => x !== g.id) : [...openPresets, g.id])}>
                          {open ? t("presets.hide") : t("presets.show")}
                        </button>
                        <button
                          className="link quiet"
                          onClick={() =>
                            void saveRules(list.rules.filter((r) => r.source !== g.id)).then((ok) => ok && setNote(t("presets.removed", { name: g.name })))
                          }
                        >
                          {t("presets.remove")}
                        </button>
                      </li>
                    );
                  })}
                </ul>
              )}
              {list.rules.length === 0 ? null : shown.length === 0 ? (
                query.trim() && <p className="rule-empty">{t("policy.noMatch", { q: query.trim() })}</p>
              ) : (
                <table className="rule-table">
                  <thead>
                    <tr>
                      <th scope="col">{t("policy.type")}</th>
                      <th scope="col">{t("policy.target")}</th>
                      <th scope="col">{t("policy.comment")}</th>
                      <th scope="col">
                        <span className="sr-only">{t("policy.actions")}</span>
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
                            <span className="r-missing" title={t("policy.missingTitle")}>
                              <svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true">
                                <path d="M8 1.5 15 14H1z" />
                                <path d="M8 6v4M8 11.5v1" />
                              </svg>
                              {t("policy.fileNotFound")}
                            </span>
                          )}
                        </td>
                        <td className="r-comment">
                          {r.source && <span className="preset-badge">{t("presets.badge")}</span>} {r.comment}
                        </td>
                        <td className="r-act">
                          <button
                            className="link quiet"
                            aria-label={t("policy.removeName", { value: r.value })}
                            onClick={() => void saveRules(list.rules.filter((x) => ruleKey(x) !== ruleKey(r)))}
                          >
                            {t("policy.remove")}
                          </button>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              )}
              {rows.length < shown.length && (
                <p className="rule-more">
                  {t("policy.showingFirst", { cap: ROW_CAP, n: shown.length })}{" "}
                  <button
                    type="button"
                    className="link"
                    onClick={() => {
                      setShowAll(true);
                      // The button goes away: hand focus to the first row it revealed.
                      requestAnimationFrame(() => document.querySelector<HTMLElement>(`.rule-table tbody tr:nth-child(${ROW_CAP + 1}) button`)?.focus());
                    }}
                  >
                    {t("policy.showAll")}
                  </button>
                </p>
              )}
            </div>
          )}
          <p className="screen-foot">
            {t("policy.checkOnStatus")}{" "}
            <button className="link" onClick={onOpenStatus}>
              {t("policy.openStatus")}
            </button>
          </p>
        </>
      )}
    </div>
  );
}
