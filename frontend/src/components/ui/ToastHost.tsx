import React from "react";
import { AlertCircle, AlertTriangle, CheckCircle2, Info, X } from "lucide-react";
import { useT } from "../../lib/i18n";
import { useToastStore, type ToastKind } from "./useToastStore";

function toastIcon(kind: ToastKind) {
  switch (kind) {
    case "success":
      return CheckCircle2;
    case "warning":
      return AlertTriangle;
    case "error":
      return AlertCircle;
    default:
      return Info;
  }
}

export const ToastHost: React.FC = () => {
  const t = useT();
  const items = useToastStore((s) => s.items);
  const dismiss = useToastStore((s) => s.dismiss);

  if (items.length === 0) return null;

  return (
    <div className="ds-toast-host" aria-live="polite" aria-relevant="additions text">
      {items.map((item) => {
        const Icon = toastIcon(item.kind);
        return (
          <div
            key={item.id}
            className={`ds-toast ds-toast--${item.kind}`}
            role={item.kind === "error" ? "alert" : "status"}
          >
            <Icon size={15} className="ds-toast__icon" aria-hidden="true" />
            <span className="ds-toast__message">{item.message}</span>
            {item.action && (
              <button
                type="button"
                className="ds-toast__action"
                onClick={() => {
                  const fn = item.action?.onClick;
                  dismiss(item.id);
                  fn?.();
                }}
              >
                {item.action.label}
              </button>
            )}
            <button
              type="button"
              className="ds-toast__close"
              onClick={() => dismiss(item.id)}
              aria-label={t("dialog.close")}
              title={t("dialog.close")}
            >
              <X size={13} />
            </button>
          </div>
        );
      })}
    </div>
  );
};
