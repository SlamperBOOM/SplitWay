import { linux } from "../api";
import { t } from "../i18n";

const steps = ["stepProfile", "stepConnect", "stepRoute"] as const;

export function GettingStarted() {
  return (
    <ol className="intro-steps">
      {steps.map((step) => (
        <li key={step}>
          <h3>{t(`help.${step}`)}</h3>
          <p>{t(`help.${step}Body`)}</p>
        </li>
      ))}
    </ol>
  );
}

interface Props {
  automatic: boolean;
  target?: "status" | "profiles";
  onClose: (target?: "status" | "profiles" | "restore") => void;
}

export function IntroActions({ automatic, target, onClose }: Props) {
  return (
    <>
      {!linux && target === "profiles" && <button className="link" onClick={()=>onClose("restore")}>{t("settings.backupImport")}</button>}
      <span className="grow" />
      {target && (
        <button type="button" className="link" onClick={() => onClose()}>
          {automatic ? t("help.skip") : t("common.close")}
        </button>
      )}
      <button type="button" autoFocus onClick={() => onClose(target)}>
        {target === "profiles" ? t("add.open") : target === "status" ? t("help.goStatus") : t("common.close")}
      </button>
    </>
  );
}
