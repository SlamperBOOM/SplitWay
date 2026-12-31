import { useEffect, useState } from "react";
import { api, formatBytes, message, on, type BackupView, type BackupStatus, type BackupReceipt, type Profile } from "../api";
import { t, language } from "../i18n";
import { Window } from "./Window";

function failure(e: unknown) {
  const raw = e instanceof Error ? e.message : String(e);
  const known = {
    BACKUP_CANCELED: t("archive.cancel"), BACKUP_ADMIN_REQUIRED: t("err.BACKUP_ADMIN_REQUIRED"),
    BACKUP_CHANGED: t("archive.changed"), BACKUP_WRITE: t("archive.writeError"), BACKUP_VERIFY: t("archive.verifyError"),
    BACKUP_OLDER: t("archive.older"), BACKUP_JOB: t("archive.jobError"), PROFILE_INVALID: t("archive.invalid"),
    BACKUP_TOO_LARGE: t("archive.limit"),
  };
  return Object.entries(known).find(([key]) => raw.includes(key))?.[1] ?? message(e);
}
function Contents({ view }: { view: BackupView }) {
  return <div className="archive-list">
    {view.Created && <p>{new Date(view.Created).toLocaleString(language())} · SplitWay {view.Version}</p>}
    {([["profiles", view.Profiles], ["policies", view.Policies], ["lists", view.Lists]] as const).map(([key, names]) =>
      <details key={key}><summary>{t(`archive.${key}`)} <strong>{names?.length ?? 0}</strong></summary>
        {names?.map((name, i) => <div key={i}><bdi>{name}</bdi></div>)}
      </details>)}
    <details><summary>{t("archive.preferences")}</summary>{t("archive.settingsHint")}</details>
  </div>;
}
export function Automatic({ revision }: {revision: string}) {
  const [job, set] = useState<BackupStatus>();
  const [error, fail] = useState("");
  useEffect(() => {
    let active = true;
    const load = () => api.backupStatus().then(v => { if (active) { set(v); fail(""); } }, e => { if (active) fail(failure(e)); });
    void load();
    const timer = setInterval(load, 15000);
    return () => {active = false; clearInterval(timer);};
  }, [revision]);
  return <div className="set-row">
    <div className="set-text"><strong>{t("archive.auto")}</strong>
      {job?.Enabled ? <><p>{job.Path}</p><p>{t("archive.last")} · {new Date(job.Last).toLocaleString(language())}</p></> : <p>{t("archive.inactive")}</p>}
      {(error || job?.Problem) && <div role="alert" className="banner error">{error || failure(job?.Problem)}</div>}
    </div>
    {(job?.Enabled || job?.Problem) && <button className="secondary" onClick={() => api.disableBackup().then(() => set(undefined), e => fail(failure(e)))}>{t("archive.off")}</button>}
  </div>;
}
export function ProfileFile({profile, close}: {profile: Profile; close: (msg?: string) => void}) {
  const [busy, set] = useState(false);
  const [error, fail] = useState("");
  const cancel = () => { if (!busy) close(); };
  return <Window title={t("archive.profile")} onClose={cancel} foot={<>
    <button className="link" disabled={busy} onClick={cancel}>{t("common.cancel")}</button>
    <button disabled={busy} onClick={async () => {
      set(true);
      try { close(await api.saveProfileFile(profile.id) ? t("archive.saved") : t("archive.cancel")); }
      catch (e) {fail(failure(e));set(false);}
    }}>{t("archive.profile")}</button></>}>
    <strong>{profile.name} · {profile.protocol === "openvpn" ? ".ovpn" : ".conf"}</strong>
    <p>{t("archive.warning")}</p>
    {error && <div role="alert" className="banner error">{error}</div>}
  </Window>;
}

type Step = "summary"|"password"|"rights"|"preview"|"confirm"|"done";
type Stage = "wait"|"write"|"verify"|"restore"|"unlock"|"uac";
export function Archive({save, onDone, onClose}: {save: boolean; onDone: (s: string) => void; onClose: () => void}) {
  const [step, move] = useState<Step>("summary");
  const [view, setView] = useState<BackupView>();
  const [file, choose] = useState("");
  const [system, warn] = useState(false);
  const [pw, password] = useState("");
  const [repeat, confirm] = useState("");
  const [show, toggle] = useState(false);
  const [auto, enable] = useState(false);
  const [replace, change] = useState(false);
  const [stage, busy] = useState<Stage>();
  const [error, fail] = useState("");
  const [receipt, setReceipt] = useState<BackupReceipt>();
  const [result, finish] = useState("");
  const [wasAuto, setWasAuto] = useState(false);
  const run = async (label: Stage, action: () => Promise<void>) => {
    busy(label); fail("");
    try { await action(); } catch (e) {fail(failure(e));} finally {busy(undefined);}
  };
  const load = () => run("wait", async () => {setView(await api.backupSummary());});
  useEffect(() => {
    if (save) void load();
    return on<Stage>("backup.stage", busy);
  }, []);
  const pick = () => run("wait", async () => {
    const dest = save ? await api.chooseDestination() : {Path: await api.pickBackup(), System:false};
    if (!dest.Path) return fail(t("archive.cancel"));
    choose(dest.Path); warn(dest.System); move("password"); password(""); confirm(""); toggle(false);
  });
  const close = () => { if (!stage) result ? onDone(result) : onClose(); };
  const apply = () => run("restore", async () => {
    const counts = await api.importBackup(pw, replace ? "replace" : "merge");
    finish(t("settings.backupDone", {...counts})); move("done");
  });
  const invalid = save ? [...pw].length < 10 || pw !== repeat : !pw;
  const next = () => {
    switch (step) {
      case "summary": return save && !view ? load() : pick();
      case "password":
        if (invalid) return;
        toggle(false);
        if (save) return move("rights");
        return run("unlock", async () => {
          const preview = await api.previewBackup(pw);
          setWasAuto((await api.backupStatus()).Enabled);
          setView(preview); change(preview.Clean); move("preview");
        });
      case "rights": return run("uac",async () => {
        const r = await api.saveArchive(pw,auto);
        setReceipt(r); password(""); confirm(""); move("done"); finish(t("archive.ready"));
        if (r.Warning) fail(failure(r.Warning));
      });
      case "preview": return replace && !view?.Clean ? move("confirm") : apply();
      case "confirm": return apply();
      case "done":
        if (!save && auto) return run("uac",async () => {await api.enableRestoredBackup(pw); onDone(result);});
        close();
    }
  };
  const back = () => {
    fail(""); toggle(false);
    if (step === "password") {password("");confirm("");move("summary");}
    else move(step === "confirm" ? "preview" : "password");
  };
  const labels = {
    summary: save ? view ? t("archive.where") : t("archive.retry") : t("settings.backupChoose"),
    password: save ? t("archive.next") : t("archive.view"),
    rights: t("archive.grant"), preview: replace && !view?.Clean ? t("archive.next") : t("archive.apply"),
    confirm: t("archive.confirm"), done: t("archive.done")
  };
  const checkbox = <div><label><input type="checkbox" checked={auto} onChange={e => enable(e.target.checked)}/> {t("archive.auto")}</label>
    {auto && <p className="muted">{t("archive.hint")}</p>}</div>;
  return <Window title={t(save ? "settings.backupExport" : "settings.backupImport")} width={510} onClose={close}
    foot={<>
      {step !== "summary" && step !== "done" && <button className="link" disabled={!!stage} onClick={back}>{t("archive.back")}</button>}
      {receipt && <button className="secondary" disabled={!!stage} onClick={() => run("wait", api.openBackupFolder)}>{t("archive.folder")}</button>}
      <span className="grow"/>
      {step !== "done" && <button className="link" disabled={!!stage} onClick={close}>{t("common.cancel")}</button>}
      <button type="submit" form="archive" disabled={!!stage || step === "password" && invalid}>{labels[step]}</button>
    </>}>
    <form id="archive" className="archive-flow" onSubmit={e => {e.preventDefault(); if (!stage) void next();}}>
      {step === "summary" && (save ? <><p>{t("settings.backupExportText")}</p>{view && <Contents view={view}/>}</> : <p>{t("settings.backupImportHint")}</p>)}
      {step !== "summary" && <strong><bdi>{file}</bdi></strong>}
      {step === "password" && <>
        {system && <div className="banner warn">{t("archive.disk")}</div>}
        <label>{t(save ? "settings.backupPassword" : "settings.backupPasswordIn")}
          <input aria-label={t(save ? "settings.backupPassword" : "settings.backupPasswordIn")} autoFocus disabled={!!stage} type={show?"text":"password"} autoComplete="off" value={pw} onChange={e=>password(e.target.value)}/></label>
        {save && <label>{t("settings.backupPassword2")}<input aria-label={t("settings.backupPassword2")} disabled={!!stage} type={show?"text":"password"} autoComplete="off" value={repeat} onChange={e=>confirm(e.target.value)}/></label>}
        <button type="button" className="link" onClick={()=>toggle(!show)}>{t(show?"archive.hide":"archive.show")}</button>
        {save && <>{!!pw && [...pw].length<10 && <small>{t("archive.short")}</small>}
          {repeat && repeat!==pw && <small>{t("settings.backupMismatch")}</small>}<p>{t("archive.keep")}</p>{checkbox}</>}
      </>}
      {step === "rights" && view && <><Contents view={view}/><p>{t("archive.rights")}</p>{auto && <strong>{t("archive.auto")}</strong>}</>}
      {step === "preview" && view && <>
        <Contents view={view}/>
        {wasAuto && <p>{t("archive.stop")}</p>}
        {view.Clean ? <p>{t("archive.fresh")}</p> : <fieldset><legend>{t("settings.backupMode")}</legend>
          {([false,true]).map(r => <label key={String(r)}><input type="radio" name="mode" checked={replace===r} onChange={()=>change(r)}/>
            {t(r?"settings.backupReplace":"settings.backupMerge")}<small>{t(r?"archive.replace":"archive.merge")}</small></label>)}
        </fieldset>}
      </>}
      {step === "confirm" && <p role="alert">{t("settings.backupConfirmReplace")}</p>}
      {step === "done" && <><strong role="status">{result}</strong>{receipt ? formatBytes(receipt.Size) : checkbox}</>}
      {stage && <p role="status">{t(`archive.${stage}`)}</p>}
      {error && <div className="banner error" role="alert">{error}</div>}
    </form>
  </Window>;
}