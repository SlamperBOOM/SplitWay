import { useState } from "react";
import { t } from "../i18n";
import { About } from "./About";
import { GettingStarted, IntroActions } from "./GettingStarted";
import { Window } from "./Window";

const topics = ["profiles", "connect", "rules", "trouble"] as const;

function Contents() {
  const [topic, setTopic] = useState<typeof topics[number]>("profiles");
  return (
    <div className="help-layout">
      <nav className="section-nav" aria-label={t("help.contents")}>
        {topics.map((item) => (
          <button key={item} type="button" aria-pressed={topic === item} onClick={() => setTopic(item)}>
            {t(`help.${item}`)}
          </button>
        ))}
      </nav>
      <section className="help-topic" aria-live="polite">
        <h3>{t(`help.${topic}Title`)}</h3>
        <p>{t(`help.${topic}1`)}</p>
        <p>{t(`help.${topic}2`)}</p>
      </section>
    </div>
  );
}

interface Props {
  about: boolean;
  intro: boolean;
  automatic: boolean;
  target?: "status" | "profiles";
  onStart: () => void;
  onClose: (target?: "status" | "profiles" | "restore") => void;
}

export function Help({ about, intro, automatic, target, onStart, onClose }: Props) {
  const foot = intro ? (
    <IntroActions automatic={automatic} target={target} onClose={onClose} />
  ) : (
    <>
      {!about && <button type="button" className="link" onClick={onStart}>{t("help.start")}</button>}
      <span className="grow" />
      <button type="button" onClick={() => onClose()}>{t("common.close")}</button>
    </>
  );

  return (
    <Window
      title={t(intro ? "help.start" : about ? "about.title" : "help.guide")}
      width={intro ? 520 : about ? 480 : 720}
      onClose={() => onClose()}
      foot={foot}
    >
      {intro ? <GettingStarted /> : about ? <About /> : <Contents />}
    </Window>
  );
}
