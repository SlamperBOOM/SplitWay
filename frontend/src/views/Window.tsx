import { useEffect, useId, useRef, useState, type KeyboardEvent, type ReactNode, type Ref } from "react";
import { createPortal } from "react-dom";
import { t } from "../i18n";

interface Props {
  title: string;
  onClose: () => void;
  width?: number;
  bodyRef?: Ref<HTMLDivElement>;
  tabs?: ReactNode; // under the head, in the list-tab style
  foot?: ReactNode; // secondary actions first; a .grow spacer pushes Cancel and the primary right
  children: ReactNode;
}

const focusable = "button:not(:disabled), input:not(:disabled), select:not(:disabled), textarea:not(:disabled), [href], [tabindex]:not([tabindex='-1'])";

/** The in-app window: a flat sheet over a scrim that covers the whole window (DESIGN.md, the one
 * exception to the Flat Sheet Rule). Esc and ✕ close it; focus is kept inside and goes back to
 * the control that opened it. */
export function Window({ title, onClose, width = 520, bodyRef, tabs, foot, children }: Props) {
  const box = useRef<HTMLDivElement>(null);
  const titleId = useId();
  const close = useRef(onClose);
  close.current = onClose;
  const [opener] = useState(() => document.activeElement as HTMLElement | null); // read before an autoFocus child takes focus

  useEffect(() => {
    const el = box.current;
    if (!el?.contains(document.activeElement)) {
      // The first field, else the first control after ✕.
      const first = el?.querySelector<HTMLElement>("input:not([type=radio]):not(:disabled), textarea, select") ?? el?.querySelectorAll<HTMLElement>(focusable)[1];
      (first ?? el)?.focus();
    }
    return () => {
      // A Windows toast can activate the window without a focused control.
      if (opener?.isConnected && opener !== document.body && opener.getClientRects().length) {
        opener.focus({ preventScroll: true });
      }
      if (document.activeElement === document.body) {
        document.querySelector<HTMLElement>('[role="tab"][aria-selected="true"]')?.focus({ preventScroll: true });
      }
    };
  }, [opener]);

  const keys = (e: KeyboardEvent) => {
    if (e.key === "Escape") {
      e.stopPropagation();
      close.current();
      return;
    }
    if (e.key !== "Tab" || !box.current) return;
    const all = [...box.current.querySelectorAll<HTMLElement>(focusable)].filter((x) => x.getClientRects().length > 0);
    if (all.length === 0) return;
    const [a, z] = [all[0], all[all.length - 1]];
    if (e.shiftKey && document.activeElement === a) {
      e.preventDefault();
      z.focus();
    } else if (!e.shiftKey && document.activeElement === z) {
      e.preventDefault();
      a.focus();
    }
  };

  return createPortal(
    <div className="scrim" onMouseDown={(e) => { if (e.target === e.currentTarget) e.preventDefault(); }}>
      <div className="win" role="dialog" aria-modal="true" aria-labelledby={titleId} ref={box} tabIndex={-1} style={{ width }} onKeyDown={keys}>
        <div className="win-head">
          <h2 id={titleId}>{title}</h2>
          <button type="button" className="link win-x" aria-label={t("common.close")} onClick={onClose}>
            ✕
          </button>
        </div>
        {tabs}
        <div className="win-body" ref={bodyRef}>{children}</div>
        {foot && <div className="win-foot">{foot}</div>}
      </div>
    </div>,
    document.body,
  );
}
