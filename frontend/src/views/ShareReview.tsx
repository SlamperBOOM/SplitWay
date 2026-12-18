import { useId, useRef } from "react";
import type { ShareAction } from "../api";
import { t } from "../i18n";
import { Window } from "./Window";

export interface PendingShare {
  id: string;
  name: string;
  profile: boolean;
  action: ShareAction;
}

interface Props {
  review: PendingShare;
  onCancel: (id: string) => void;
  onConfirm: (id: string) => void;
}

export function ShareReview({ review, onCancel, onConfirm }: Props) {
  const description = useId();
  const submitted = useRef(false);
  const { action, name, profile } = review;
  const qr = action === "qr";
  const risk = qr
    ? t(profile ? "share.qrProfile" : "share.qrSubscription")
    : t(profile ? "share.profileWarning" : "share.subscriptionWarning");

  const decide = (accept: boolean) => {
    if (submitted.current) return;
    submitted.current = true;
    if (accept) onConfirm(review.id);
    else onCancel(review.id);
  };

  return (
    <Window
      title={t(qr ? "share.askQR" : profile ? "share.askProfile" : "share.askSubscription")}
      onClose={() => decide(false)}
      width={480}
      foot={
        <>
          <span className="grow" />
          <button type="button" className="link" autoFocus aria-describedby={description} onClick={() => decide(false)}>
            {t("common.cancel")}
          </button>
          <button type="button" aria-describedby={description} onClick={() => decide(true)}>
            {t(qr ? "share.confirmQR" : "share.confirmCopy")}
          </button>
        </>
      }
    >
      <div className="share-review" id={description}>
        <div className="share-target">
          <svg width="26" height="26" viewBox="0 0 24 24" aria-hidden="true">
            {qr ? (
              <path d="M3 3h6v6H3z M15 3h6v6h-6z M3 15h6v6H3z M12 3v3 M12 9v3H7 M3 12h1 M12 16v5 M15 12h3v3 M21 12v5h-3v4 M15 16v2 M21 21h.1" />
            ) : (
              <path d="M8 8h12v13H8z M5 16H3V3h12v2" />
            )}
          </svg>
          <div>
            <span>{t(profile ? "share.profile" : "share.subscription")}</span>
            <bdi>{name}</bdi>
          </div>
        </div>
        <div className="share-risk">
          <p>{risk}{profile && " " + t("share.sharedKeys")}</p>
          {!qr && <p>{t("share.clipboardWarning")}</p>}
        </div>
        <p className="share-admin">
          <svg width="18" height="18" viewBox="0 0 24 24" aria-hidden="true">
            <path d="M12 2 4 5v6c0 5 4 9 8 11 4-2 8-6 8-11V5z M12 2v20 M4 11h16" />
          </svg>
          {t("share.admin")}
        </p>
      </div>
    </Window>
  );
}
