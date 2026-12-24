import { useEffect, useState } from "react";
import { api, linux } from "../api";
import { t } from "../i18n";

const icon = new URL("../../../tools/mkicon/app.svg", import.meta.url).href;

export function About() {
  const [version, setVersion] = useState<string>();
  const [openFailed, setOpenFailed] = useState(false);

  useEffect(() => {
    void api.appVersion().then(setVersion, () => setVersion(""));
  }, []);

  const openRepository = async () => {
    setOpenFailed(false);
    try {
      await api.openRepository();
    } catch {
      setOpenFailed(true);
    }
  };

  return (
    <div className="about">
      <div className="about-brand">
        <img src={icon} width={56} height={56} alt="" />
        <div>
          <h3>{linux ? "SplitWay" : "Splitway"}</h3>
          <span className="muted" aria-live="polite">
            {version === "" ? t("about.unknownVersion") : t("about.version", { version: version ?? "…" })}
          </span>
        </div>
      </div>
      <p>{t("about.description")}</p>
      <dl>
        <div>
          <dt>GitHub</dt>
          <dd>
            <button type="button" className="link inline" onClick={() => void openRepository()}>
              SlamperBOOM/SplitWay <span aria-hidden="true">↗</span>
            </button>
          </dd>
        </div>
        <div>
          <dt>{t("about.license")}</dt>
          <dd>{t("about.licenseName")}</dd>
        </div>
      </dl>
      {openFailed && <div className="banner error" role="alert">{t("app.releaseOpenFailed")}</div>}
      <p className="muted">© 2026 SlamperBOOM</p>
    </div>
  );
}
