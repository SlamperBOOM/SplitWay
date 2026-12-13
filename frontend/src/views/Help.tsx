import { useId, useLayoutEffect, useRef, useState } from "react";
import { t } from "../i18n";
import { About } from "./About";
import { GettingStarted, IntroActions } from "./GettingStarted";
import { Window } from "./Window";

const topics = ["profiles", "connect", "rules", "trouble"] as const;

function Contents() {
  const id = useId();
  const jump = (topic: string) => {
    const section = document.getElementById(`${id}-${topic}`);
    section?.focus({ preventScroll: true });
    section?.scrollIntoView({ block: "start" });
  };
  return (
    <>
      <nav className="help-toc" aria-label={t("help.contents")}>
        {topics.map((topic) => (
          <button key={topic} type="button" className="link" onClick={() => jump(topic)}>
            {t(`help.${topic}`)}
          </button>
        ))}
      </nav>
      {topics.map((topic) => (
        <section key={topic} className="help-topic" id={`${id}-${topic}`} tabIndex={-1} aria-labelledby={`${id}-${topic}-title`}>
          <h3 id={`${id}-${topic}-title`}>{t(`help.${topic}Title`)}</h3>
          <p>{t(`help.${topic}1`)}</p>
          <p>{t(`help.${topic}2`)}</p>
        </section>
      ))}
    </>
  );
}

interface Props {
  intro: boolean;
  automatic: boolean;
  target?: "status" | "profiles";
  onStart: () => void;
  onClose: (target?: "status" | "profiles") => void;
}

export function Help({ intro, automatic, target, onStart, onClose }: Props) {
  const [about, setAbout] = useState(false);
  const body = useRef<HTMLDivElement>(null);
  const aboutButton = useRef<HTMLButtonElement>(null);
  const savedScroll = useRef<number | null>(null);

  const openAbout = () => {
    savedScroll.current = body.current?.scrollTop ?? 0;
    setAbout(true);
  };

  useLayoutEffect(() => {
    if (!body.current || savedScroll.current === null) return;
    body.current.scrollTop = about ? 0 : savedScroll.current;
    if (!about) {
      aboutButton.current?.focus({ preventScroll: true });
      savedScroll.current = null;
    }
  }, [about]);

  const foot = intro ? (
    <IntroActions automatic={automatic} target={target} onClose={onClose} />
  ) : (
    <>
      {about ? (
        <button type="button" className="link" autoFocus onClick={() => setAbout(false)}>{t("about.back")}</button>
      ) : (
        <>
          <button type="button" className="link" onClick={onStart}>{t("help.start")}</button>
          <button type="button" className="link" ref={aboutButton} onClick={openAbout}>{t("about.title")}</button>
        </>
      )}
      <span className="grow" />
      <button type="button" onClick={() => onClose()}>{t("common.close")}</button>
    </>
  );

  return (
    <Window
      title={t(intro ? "help.start" : about ? "about.title" : "help.guide")}
      width={intro ? 520 : about ? 480 : 640}
      bodyRef={body}
      onClose={() => onClose()}
      foot={foot}
    >
      {intro ? <GettingStarted /> : about ? <About /> : <Contents />}
    </Window>
  );
}
