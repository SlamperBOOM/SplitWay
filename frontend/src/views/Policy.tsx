import { useCallback, useEffect, useMemo, useRef, useState, type FormEvent, type KeyboardEvent } from "react";
import { PresetCatalog, PresetTools, RuleFileTools, presetName, usePresetCatalog } from "./Rules";
import { hasRule, ruleKey, RuleEdits } from "../ruleEdits";
import { ModePlan } from "./ModePlan";
import { Window } from "./Window";
import { api, editsLocked, linux, listConflict, message, on, type Applied, type Policy as PolicyT, type PolicyFileExport, type PolicyMode, type Preset, type Profile, type Rule, type RuleKind, type RuleList, type Status } from "../api";
import { errorText, t, type Key } from "../i18n";

interface Props {
  profiles: Profile[];
  status: Status;
  backupRevision: number;
  visible: boolean;
  onOpenProfile: (id: string) => void;
}

const kindLabel = (k: RuleKind) => t(`kind.${k}`);
const ROW_CAP = 300; // rows rendered before "Show all"
const typeKeys: PolicyMode[] = ["blacklist", "whitelist"];

// Linux also accepts a full executable path typed into the search field.
type Detected = { kind: RuleKind; value: string } | { error: Key };
const octets = (v: string) => v.split(".").every((o) => Number(o) <= 255);
function detect(text: string): Detected {
  let v = text.trim();
  if (linux && v.startsWith("/")) return { kind: "app", value: v };
  if (v.includes("://")) {
    try {
      v = new URL(v).hostname.replace(/^\[|\]$/g, ""); // a pasted link adds its host
    } catch {
      return { error: "find.invalid" };
    }
  }
  v = v.toLowerCase();
  if (/[\\/].*\.exe$/i.test(text) && !text.includes("://")) return { error: "find.useApp" };
  const v4 = /^\d{1,3}(\.\d{1,3}){3}$/;
  const [addr, bits, extra] = v.split("/");
  if (extra === undefined && bits !== undefined) {
    const n = Number(bits);
    if (/^\d+$/.test(bits) && ((v4.test(addr) && octets(addr) && n <= 32) || (addr.includes(":") && /^[0-9a-f:.]+$/.test(addr) && n <= 128))) return { kind: "cidr", value: v };
    return { error: "find.invalid" };
  }
  if (v4.test(v)) return octets(v) ? { kind: "ip", value: v } : { error: "find.invalid" };
  if (v.includes(":") && /^[0-9a-f:.]+$/.test(v) && (v.match(/:/g)?.length ?? 0) >= 2) return { kind: "ip", value: v };
  if (v.startsWith("*.")) return { kind: "domainWildcard", value: v };
  return { kind: "domain", value: v };
}

export function Policy({ profiles, status, backupRevision, visible, onOpenProfile }: Props) {
  const [policies, setPolicies] = useState<PolicyT[]>([]);
  const [loaded, setLoaded] = useState(false);
  const [lists, setLists] = useState<Record<string, RuleList>>({});
  const [selId, setSelId] = useState<string>();
  const [missing, setMissing] = useState<string[]>([]);
  const [confirmMissing, setConfirmMissing] = useState(false);
  const [removingMissing, setRemovingMissing] = useState(false);
  const [query, setQuery] = useState("");
  const [comment, setComment] = useState("");
  const [error, setError] = useState<string>();
  const [note, setNote] = useState<string>();
  const [warning, setWarning] = useState<string>();
  const [presets, setPresets] = useState<Preset[]>([]);
  const catalog = usePresetCatalog(visible, setPresets);
  const [showCatalog, setShowCatalog] = useState(false);
  const [expanded, setExpanded] = useState<Record<string, string[]>>({});
  const catalogReturn = useRef("preset-catalog-link");
  const [renaming, setRenaming] = useState(false);
  const [newName, setNewName] = useState("");
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [creating, setCreating] = useState(false);
  const [createMode, setCreateMode] = useState<PolicyMode>("blacklist");
  const [shareBusy, setShareBusy] = useState(false);
  const [pendingExport, setPendingExport] = useState<{ name: string; file: PolicyFileExport }>();
  const [help, setHelp] = useState(false);
  // The table header sticks right under the bar, whose height changes with banners and hints.
  const barRef = useRef<HTMLDivElement>(null);
  const loadRequest = useRef(0);

  const load = useCallback(async (select?: string) => {
    const request = ++loadRequest.current;
    try {
      const ps = await api.listPolicies();
      const ls = await Promise.all(ps.map((p) => api.getRuleList(p.listId).catch(() => undefined)));
      if (request !== loadRequest.current) return;
      setPolicies(ps);
      setLists(Object.fromEntries(ls.filter((l): l is RuleList => !!l).map((l) => [l.id, l])));
      if (select) setSelId(select);
    } catch (e) {
      if (request === loadRequest.current) setError(message(e));
    } finally {
      if (request === loadRequest.current) setLoaded(true);
    }
  }, []);
  useEffect(() => void load(), [load, backupRevision]);

  const policy = policies.find((p) => p.id === selId) ?? policies[0];
  const list = policy && lists[policy.listId];
  const openPresets = policy && expanded[policy.id];
  const expandPreset = (id: string, open: boolean) => {
    if (!policy) return;
    setExpanded((previous) => {
      const current = previous[policy.id] ?? [];
      return { ...previous, [policy.id]: open ? [...current, id] : current.filter((x) => x !== id) };
    });
  };
  const attached = useMemo(() => {
    const ids = new Set<string>();
    for (const l of Object.values(lists)) for (const rule of l.rules) if (rule.source) ids.add(rule.source);
    return ids;
  }, [lists]);
  const setList = (l: RuleList) => setLists((m) => ({ ...m, [l.id]: l }));
  const users = policy ? profiles.filter((p) => p.policyId === policy.id) : [];
  const locked = editsLocked(status);
  const connectedUser = status.state === "Connected" && users.some((p) => p.id === status.profileId);

  useEffect(() => {
    const bar = barRef.current;
    if (!bar) return;
    const scroller = bar.closest(".pol-main");
    const sheet = bar.parentElement;
    if (!scroller || !sheet) return;
    const ro = new ResizeObserver(() => {
      // A tall import report must scroll away so the last rule remains reachable.
      const pinned = bar.offsetHeight + 100 < scroller.clientHeight;
      bar.classList.toggle("unpinned", !pinned);
      sheet.style.setProperty("--bar-h", pinned ? `${bar.offsetHeight}px` : "0px");
    });
    ro.observe(bar);
    ro.observe(scroller);
    return () => ro.disconnect();
  }, [!!list, showCatalog, visible]);

  // A new policy starts fresh: no search, no open dialogs from the last one.
  useEffect(() => {
    setQuery("");
    setComment("");
    setRenaming(false);
    setConfirmDelete(false);
    setNote(undefined);
  }, [policy?.id]);

  // Recheck when returning to the Linux editor after restoring an executable.
  const checkPaths = !linux || visible;
  useEffect(() => {
    setConfirmMissing(false);
    setMissing([]);
    if (!checkPaths) return;
    const apps = list?.rules.filter((r) => r.kind === "app").map((r) => r.value) ?? [];
    let current = true;
    if (apps.length) void api.missingPaths(apps).then(
      (paths) => { if (current) setMissing(paths); },
      (err) => { if (current) setError(message(err)); },
    );
    return () => { current = false; };
  }, [list, checkPaths]);

  useEffect(() => {
    void api.listPresets().then(setPresets, (e) => setError(message(e)));
    const offs = [
      on<Applied>("policy.applied", (a) => setNote(t("policy.applied", { ms: a.durationMs, rules: t("count.rules", { n: a.ruleCount }) }))),
      on<{ code: string; message: string }>("warning", (w) => setWarning(errorText(w.code, w.message))),
    ];
    return () => offs.forEach((off) => off());
  }, []);

  const q = query.trim();
  const shown = useMemo(() => {
    const ql = q.toLowerCase();
    const rules = list?.rules ?? [];
    return ql
      ? rules.filter((r) => r.value.toLowerCase().includes(ql) || r.comment?.toLowerCase().includes(ql) || kindLabel(r.kind).toLowerCase().includes(ql))
      : rules.filter((r) => !r.source || openPresets?.includes(r.source)); // a preset's rules stay folded until asked for
  }, [list, q, openPresets]);
  // The presets in the list and how many rules each added, in list order.
  const groups = useMemo(() => {
    const n = new Map<string, number>();
    for (const r of list?.rules ?? []) if (r.source) n.set(r.source, (n.get(r.source) ?? 0) + 1);
    return [...n].map(([id, count]) => {
      const p = presets.find((x) => x.id === id);
      return { id, count, preset: p };
    });
  }, [list, presets]);
  // A list of thousands renders its first rows; the rest on request (search narrows it anyway).
  const [showAll, setShowAll] = useState(false);
  useEffect(() => setShowAll(false), [list?.id, q]);
  const rows = showAll ? shown : shown.slice(0, ROW_CAP);
  // Search matches comments and substrings. Only an exact normalized key
  // (including the kind) prevents insertion. Ignore late replies while typing.
  const [preview, setPreview] = useState<{ query: string; candidate: Detected }>();
  useEffect(() => {
    if (!q || locked) return;
    const input = detect(q);
    if ("error" in input) {
      setPreview({ query: q, candidate: input });
      return;
    }
    let current = true;
    void api.normalizeRule(input).then(
      (rule) => { if (current) setPreview({ query: q, candidate: rule ?? { error: input.kind === "app" ? "err.LINUX_APP" : "find.invalid" } }); },
      (err) => { if (current) setError(message(err)); },
    );
    return () => { current = false; };
  }, [q, locked]);
  const candidate = !locked && q && preview?.query === q ? preview.candidate : undefined;
  const offer = candidate && ("error" in candidate
    ? (shown.length === 0 ? candidate : undefined)
    : (list && hasRule(list.rules, candidate) ? undefined : candidate));

  const savePolicy = async (p: PolicyT) => {
    setError(undefined);
    try {
      const saved = await api.savePolicy(p);
      setPolicies((ps) => ps.map((x) => (x.id === saved.id ? saved : x)));
      setWarning(undefined);
      return true;
    } catch (e) {
      setError(message(e));
      return false;
    }
  };

  const setType = async (mode: PolicyMode) => {
    if (!policy || policy.mode === mode) return;
    if (await savePolicy({ ...policy, mode })) setNote(connectedUser ? t("policy.reconnectApply") : undefined);
  };

  const [saves] = useState(() => new RuleEdits());
  const saveRules = async (edit: (current: Rule[]) => Rule[]) => {
    if (!list) return false;
    setError(undefined);
    setNote(undefined);
    try {
      const saved = await saves.enqueue(list, edit, api.saveRuleList);
      if (!saved) return false;
      setList(saved);
      setWarning(undefined);
      return true;
    } catch (e) {
      if (listConflict(e)) await load();
      setError(message(e));
      return false;
    }
  };

  // Linux validates every remaining executable on save. Remove invalid paths
  // together, checking again in case one was restored during confirmation.
  const removeMissing = async () => {
    if (!list || !confirmMissing || locked || removingMissing) return;
    setRemovingMissing(true);
    try {
      const paths = new Set(await api.missingPaths(missing));
      if (paths.size === 0) setMissing([]);
      else await saveRules((rows) => rows.filter((r) => r.kind !== "app" || !paths.has(r.value)));
    } catch (e) {
      setError(message(e));
    } finally {
      setRemovingMissing(false);
      setConfirmMissing(false);
    }
  };

  const addRule = async (rule: Rule) => {
    if (!list) return;
    if (await saveRules((current) => [...current, rule])) {
      setQuery("");
      setComment("");
    }
  };

  const create = async (e: FormEvent) => {
    e.preventDefault();
    setError(undefined);
    try {
      const p = await api.createPolicy(newName.trim(), createMode);
      setCreating(false);
      setNewName("");
      await load(p.id);
    } catch (err) {
      setError(message(err));
    }
  };

  const remove = async () => {
    if (!policy) return;
    setError(undefined);
    try {
      await api.deletePolicy(policy.id);
      setConfirmDelete(false);
      setSelId(undefined);
      await load();
      requestAnimationFrame(() => document.getElementById("new-policy")?.focus());
    } catch (e) {
      setError(message(e));
    }
  };

  const importPolicy = async () => {
    setShareBusy(true);
    setError(undefined);
    try {
      const imported = await api.importPolicyFile();
      if (!imported) return;
      await load(imported.id);
      requestAnimationFrame(() => document.getElementById(`pol-${imported.id}`)?.focus());
    } catch (e) {
      setError(message(e));
    } finally {
      setShareBusy(false);
    }
  };

  const exportPolicy = async (selection: PolicyT) => {
    setShareBusy(true);
    setError(undefined);
    try {
      const file = await api.preparePolicyExport(selection.id);
      if (file.omittedApps > 0) setPendingExport({ name: selection.name, file });
      else await api.savePolicyFile(selection.name, file.content);
    } catch (e) {
      setError(message(e));
    } finally {
      setShareBusy(false);
    }
  };

  const saveConfirmedExport = async ({ name, file }: NonNullable<typeof pendingExport>) => {
    setPendingExport(undefined);
    setShareBusy(true);
    try {
      await api.savePolicyFile(name, file.content);
    } catch (e) {
      setError(message(e));
    } finally {
      setShareBusy(false);
      requestAnimationFrame(() => document.getElementById("policy-export")?.focus());
    }
  };

  const cancelExport = () => {
    setPendingExport(undefined);
    requestAnimationFrame(() => document.getElementById("policy-export")?.focus());
  };

  // Up and down move along the policy list, as in a list box.
  const listKeys = (e: KeyboardEvent, i: number) => {
    const to = { ArrowDown: i + 1, ArrowUp: i - 1, Home: 0, End: policies.length - 1 }[e.key];
    if (to === undefined) return;
    e.preventDefault();
    const next = policies[(to + policies.length) % policies.length];
    setSelId(next.id);
    document.getElementById(`pol-${next.id}`)?.focus();
  };
  // The type switch is one radio group: arrow keys move and throw, as native radios do.
  const typeArrows = (e: KeyboardEvent) => {
    if (locked || !policy || !["ArrowLeft", "ArrowRight", "ArrowUp", "ArrowDown"].includes(e.key)) return;
    e.preventDefault();
    const next = policy.mode === "blacklist" ? "whitelist" : "blacklist";
    document.getElementById(`type-${next}`)?.focus();
    void setType(next);
  };

  const usage = (p: PolicyT) => {
    const us = profiles.filter((x) => x.policyId === p.id);
    return us.length === 0 ? t("policy.notUsed") : us.length === 1 ? us[0].name : t("policy.usedN", { n: us.length });
  };

  const newButton = (
    <button id="new-policy" disabled={locked} className="secondary" onClick={() => setCreating(true)}>
      {t("policy.new")}
    </button>
  );
  const importButton = (
    <button className="secondary" disabled={shareBusy} onClick={() => void importPolicy()}>
      {t("policy.importFile")}
    </button>
  );

  const banners = (
    <>
      {locked && <div className="banner warn" role="status">{t("err.LINUX_BUSY")}</div>}
      {linux && list && missing.length > 0 && (
        <div className="banner warn">
          <span role="alert">{t("linux.missing", { n: missing.length })}</span>
          <button type="button" className="secondary" disabled={locked} aria-haspopup="dialog" onClick={() => setConfirmMissing(true)}>
            {t("linux.removeMissing")}
          </button>
        </div>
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
    </>
  );

  const windows = (
    <>
      {linux && confirmMissing && list && missing.length > 0 && !locked && (
        <Window title={t("linux.removeTitle")} onClose={() => !removingMissing && setConfirmMissing(false)} width={500} foot={
          <>
            <button type="button" className="link" autoFocus disabled={removingMissing} onClick={() => setConfirmMissing(false)}>
              {t("common.cancel")}
            </button>
            <button type="button" disabled={removingMissing} onClick={() => void removeMissing()}>{t("policy.remove")}</button>
          </>
        }>
          <p>{t("linux.removeHint", { name: list.name })}</p>
          <ul style={{ overflowWrap: "anywhere" }}>{missing.map((path) => <li key={path}>{path}</li>)}</ul>
        </Window>
      )}
      {pendingExport && (
        <Window title={t("policy.exportTitle")} onClose={cancelExport} width={440} foot={
          <>
            <span className="grow" />
            <button type="button" className="link" autoFocus onClick={cancelExport}>{t("common.cancel")}</button>
            <button type="button" onClick={() => void saveConfirmedExport(pendingExport)}>{t("common.save")}</button>
          </>
        }>
          <p>{t("policy.exportOmissions", { n: pendingExport.file.omittedApps })}</p>
        </Window>
      )}
      {creating && !locked && (
        <Window
          title={t("policy.newTitle")}
          onClose={() => setCreating(false)}
          width={480}
          foot={
            <>
              <span className="grow" />
              <button type="button" className="link" onClick={() => setCreating(false)}>
                {t("common.cancel")}
              </button>
              <button type="submit" form="new-policy-form" disabled={!newName.trim()}>
                {t("policy.create")}
              </button>
            </>
          }
        >
          <form id="new-policy-form" className="win-form" onSubmit={(e) => void create(e)}>
            {linux && error && <div role="alert" className="banner error">{error}</div>}
            <label className="field">
              {t("policy.name")}
              <input value={newName} maxLength={64} onChange={(e) => setNewName(e.target.value)} />
            </label>
            <fieldset className="choice">
              <legend>{t("policy.type")}</legend>
              {typeKeys.map((m) => (
                <label key={m}>
                  <input type="radio" name="new-policy-mode" checked={createMode === m} onChange={() => setCreateMode(m)} />
                  <span>
                    {t(`mode.${m}`)} <small>— {t(`type.${m}`)}</small>
                  </span>
                </label>
              ))}
            </fieldset>
          </form>
        </Window>
      )}
      {help && (
        <Window title={t("help.title")} onClose={() => setHelp(false)} width={760} foot={<p className="help-foot">{t("help.local")}</p>}>
          <div className="help-modes">
            {(["off", "blacklist", "whitelist"] as const).map((m) => (
              <div className="help-row" key={m}>
                <div>
                  <b>{t(`help.${m}`)}</b>
                  <small>{t(`help.${m}Line`)}</small>
                </div>
                <ModePlan mode={m} />
              </div>
            ))}
          </div>
        </Window>
      )}
    </>
  );

  const openCatalog = (open: boolean, origin = "preset-catalog-link") => {
    if (open) catalogReturn.current = origin;
    setShowCatalog(open);
    requestAnimationFrame(() => {
      const target = document.getElementById(open ? "preset-catalog-title" : catalogReturn.current);
      (target ?? document.getElementById("preset-catalog-link"))?.focus();
    });
  };
  const catalogButton = (
    <button id="preset-catalog-link" className="secondary" onClick={() => openCatalog(true)}>
      {t("presets.catalog")}
    </button>
  );
  if (!loaded) return null;
  if (showCatalog) {
    return (
      <div className="screen">
        <div className="screen-head">
          <div className="screen-title"><h1 id="preset-catalog-title" tabIndex={-1}>{t("presets.catalog")}</h1></div>
          <button className="secondary" onClick={() => openCatalog(false)}>{t("presets.backToPolicies")}</button>
        </div>
        <PresetCatalog presets={presets} {...catalog} visible={visible} attached={attached} onApplied={load} />
      </div>
    );
  }
  if (!policy) {
    return (
      <div className="screen">
        <div className="screen-head">
          <div className="screen-title">
            <h1>{t("tab.rules")}</h1>
          </div>
        </div>
        {banners}
        <div className="profiles-empty">
          <h2>{t("policy.none")}</h2>
          <p className="muted">{t("policy.noneText")}</p>
          <div className="policy-actions">{newButton}{importButton}{catalogButton}</div>
        </div>
        {windows}
      </div>
    );
  }

  const offerRow = offer && (
    <tr className="r-offer">
      {"error" in offer ? (
        <td colSpan={4} className="r-offer-error">
          {t(offer.error)}
        </td>
      ) : (
        <>
          <td className="r-kind">+ {kindLabel(offer.kind)}</td>
          <td className="r-value">
            {offer.value} <span className="muted">— {t("find.noMatch")}</span>
          </td>
          <td className="r-comment">
            <input
              aria-label={t("policy.comment")}
              placeholder={t("policy.commentPlaceholder")}
              maxLength={200}
              value={comment}
              onChange={(e) => setComment(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter") void addRule({ kind: offer.kind, value: offer.value, comment: comment.trim() || undefined });
              }}
            />
          </td>
          <td className="r-act">
            <button type="button" onClick={() => void addRule({ kind: offer.kind, value: offer.value, comment: comment.trim() || undefined })}>
              {t("policy.add")}
            </button>
          </td>
        </>
      )}
    </tr>
  );
  const domainText = offer && !("error" in offer) ? offer.kind === "domain" || offer.kind === "domainWildcard" : /^[\p{L}\p{N}*][\p{L}\p{N}.-]*$/u.test(q) && !/^[\d.]+$/.test(q);

  return (
    <div className="rules-cols">
      <h1 className="sr-only">{t("tab.rules")}</h1>
      <nav className="pol-side" aria-label={t("policy.list")}>
        <div className="pol-side-in">
          <ul className="pol-list">
            {policies.map((p, i) => (
              <li key={p.id}>
                <button
                  id={`pol-${p.id}`}
                  type="button"
                  className="pol-item"
                  aria-current={p.id === policy.id ? "true" : undefined}
                  tabIndex={p.id === policy.id ? 0 : -1}
                  onClick={() => setSelId(p.id)}
                  onKeyDown={(e) => listKeys(e, i)}
                >
                  <b title={p.name}>{p.name}</b>
                  <small>
                    <span className="type-badge">{t(`badge.${p.mode}`)}</span>
                    {lists[p.listId] ? t("count.rules", { n: lists[p.listId].rules.length }) : "…"} · {usage(p)}
                  </small>
                </button>
              </li>
            ))}
          </ul>
          <div className="pol-new">{newButton}{importButton}{catalogButton}</div>
        </div>
      </nav>

      <div className="pol-main">
        <div className="pol-head">
          {renaming && !locked ? (
            <form
              className="rename grow"
              onSubmit={(e) => {
                e.preventDefault();
                void savePolicy({ ...policy, name: newName.trim() }).then(async (ok) => {
                  if (!ok) return;
                  setRenaming(false);
                  await load(); // the list is renamed with it
                  document.getElementById("policy-rename")?.focus();
                });
              }}
              onKeyDown={(e) => {
                if (e.key !== "Escape") return;
                setRenaming(false);
                requestAnimationFrame(() => document.getElementById("policy-rename")?.focus());
              }}
            >
              <input aria-label={t("policy.newName", { name: policy.name })} value={newName} maxLength={64} onChange={(e) => setNewName(e.target.value)} autoFocus />
              <button type="submit" disabled={!newName.trim()}>
                {t("common.save")}
              </button>
              <button type="button" className="link" onClick={() => setRenaming(false)}>
                {t("common.cancel")}
              </button>
            </form>
          ) : (
            <h2 className="grow" title={policy.name}>
              {policy.name}
            </h2>
          )}
          {!renaming && !locked && (
            <>
              {<button id="policy-export" className="link" disabled={shareBusy} onClick={() => void exportPolicy(policy)}>
                {t("policy.exportFile")}
              </button>}
              <button
                id="policy-rename"
                className="link"
                onClick={() => {
                  setNewName(policy.name);
                  setRenaming(true);
                  setConfirmDelete(false);
                }}
              >
                {t("profiles.rename")}
              </button>
              <button
                id="policy-delete"
                className="link"
                disabled={users.length > 0}
                title={users.length ? t("policy.deleteUsed", { names: users.map((u) => u.name).join(", ") }) : undefined}
                onClick={() => setConfirmDelete(true)}
              >
                {t("profiles.delete")}
              </button>
            </>
          )}
        </div>
        {confirmDelete && !locked && (
          <div
            className="row-confirm"
            role="alert"
            onKeyDown={(e) => {
              if (e.key !== "Escape") return;
              setConfirmDelete(false);
              document.getElementById("policy-delete")?.focus();
            }}
          >
            <span>{list?.rules.length ? t("policy.confirmDelete", { name: policy.name, n: list.rules.length }) : t("policy.confirmDeleteEmpty", { name: policy.name })}</span>
            <button onClick={() => void remove()}>{t("policy.deletePolicy")}</button>
            <button
              className="link"
              autoFocus
              onClick={() => {
                setConfirmDelete(false);
                document.getElementById("policy-delete")?.focus();
              }}
            >
              {t("common.cancel")}
            </button>
          </div>
        )}

        <div className="pol-type">
          <div className="seg" role="radiogroup" aria-label={t("policy.type")} onKeyDown={typeArrows}>
            {typeKeys.map((m) => (
              <button
                key={m}
                id={`type-${m}`}
                type="button"
                role="radio"
                disabled={locked}
                aria-checked={policy.mode === m}
                tabIndex={policy.mode === m ? 0 : -1}
                className={policy.mode === m ? "on" : undefined}
                onClick={() => void setType(m)}
              >
                {t(`mode.${m}`)}
              </button>
            ))}
          </div>
          <span className="say grow">{t(`type.${policy.mode}`)}</span>
          <button className="secondary help-btn" aria-label={t("help.title")} title={t("help.title")} onClick={() => setHelp(true)}>
            ?
          </button>
        </div>
        <p className="pol-used">
          {users.length === 0 ? (
            t("policy.unusedText")
          ) : (
            <>
              {t("policy.usedIn")}{" "}
              {users.map((u, i) => (
                <span key={u.id}>
                  {i > 0 && ", "}
                  <button className="link inline" onClick={() => onOpenProfile(u.id)}>
                    {u.name}
                  </button>
                </span>
              ))}
            </>
          )}
        </p>
        {/* One fixed slot for the apply notes, so the sheet never moves under the cursor. */}
        <p className={note ? "plan-note now" : "plan-note"} role="status">
          {note ?? t("policy.typeNote")}
        </p>
        {banners}

        {list && (
          <div className="rule-sheet">
            <div className="rule-bar" ref={barRef}>
              <div className="rule-tools">
                <div className="rule-search">
                  <input
                    type="search"
                    aria-label={t("find.label")}
                    aria-describedby={domainText ? "domain-hint" : undefined}
                    placeholder={t("find.placeholder")}
                    value={query}
                    onChange={(e) => setQuery(e.target.value)}
                    onKeyDown={(e) => {
                      // Enter adds the offered rule.
                      if (e.key === "Enter" && offer && !("error" in offer)) void addRule({ kind: offer.kind, value: offer.value, comment: comment.trim() || undefined });
                    }}
                  />
                  {/* The list shows the total; the bar counts only while a search narrows it. */}
                  <span className="count" aria-live="polite">
                    {q ? t("policy.matchCount", { shown: shown.length, total: list.rules.length }) : ""}
                  </span>
                </div>
                <button
                  type="button"
                  disabled={locked}
                  className="secondary"
                  title={t("policy.appHint")}
                  onClick={() =>
                    void api
                      .pickExecutable()
                      .then((p) => (p ? addRule({ kind: "app", value: p }) : undefined))
                      .catch((e) => setError(message(e)))
                  }
                >
                  {t("find.app")}
                </button>
                {<>
                  <PresetTools key={list.id} list={list} which={policy.mode} presets={presets} onApplied={setList} onReload={() => void load()} onError={setError} />
                  <RuleFileTools key={`file-${list.id}`} list={list} onImported={() => void load()} onError={setError} />
                </>}
              </div>
              {/* Shown while the field has focus and holds a domain; the field reads it as its description. */}
              {domainText && (
                <p className="rule-hint" id="domain-hint">
                  {t("policy.domainHint")}
                </p>
              )}
            </div>

            {list.rules.length === 0 && policy.mode === "whitelist" && (
              <div className="banner warn" role="status">
                <span>{t("policy.whitelistEmpty")}</span>
              </div>
            )}
            {list.rules.length === 0 && policy.mode !== "whitelist" && !offer && <p className="rule-empty">{t("policy.noRules")}</p>}
            {groups.length > 0 && (
              <ul className="preset-groups">
                {groups.map((g) => {
                  const open = openPresets?.includes(g.id) ?? false;
                  const retired = catalog.published && !catalog.published.has(g.id);
                  const name = g.preset ? presetName(g.preset) : g.id;
                  return (
                    <li key={g.id}>
                      <span className="preset-badge">{t("presets.badge")}</span>
                      <div className="grow">
                        {t("presets.inList", { rules: t("count.rules", { n: g.count }), name })}
                        {retired && (
                          <div className="preset-retired">
                            {t("presets.retiredHint")}{" "}
                            <button id={`retired-${g.id}`} type="button" className="link inline"
                              onClick={() => openCatalog(true, `retired-${g.id}`)}>{t("presets.openCatalog")}</button>
                          </div>
                        )}
                      </div>
                      <button className="link" aria-expanded={open} onClick={() => expandPreset(g.id, !open)}>
                        {open ? t("presets.hide") : t("presets.show")}
                      </button>
                      <button
                        className="link quiet"
                        onClick={() => void saveRules((current) => current.filter((r) => r.source !== g.id)).then((ok) => {
                          if (ok) {
                            expandPreset(g.id, false);
                            setNote(t("presets.removed", { name }));
                          }
                        })}
                      >
                        {t("presets.remove")}
                      </button>
                    </li>
                  );
                })}
              </ul>
            )}
            {(rows.length > 0 || offerRow) && (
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
                  {offerRow}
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
                          disabled={locked || (linux && missing.length > 1)}
                          aria-label={t("policy.removeName", { value: r.value })}
                          onClick={() => void saveRules((current) => current.filter((x) => ruleKey(x) !== ruleKey(r)))}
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
      </div>
      {windows}
    </div>
  );
}
