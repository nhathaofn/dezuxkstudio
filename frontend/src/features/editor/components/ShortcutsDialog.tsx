import React, { useEffect, useId, useRef, useState } from "react";
import { Keyboard, RotateCcw, X } from "lucide-react";
import { Button } from "../../../components/ui/Button";
import { useT } from "../../../lib/i18n";
import {
  SHORTCUT_ORDER,
  eventToShortcutCombo,
  loadShortcuts,
  resetShortcuts,
  saveShortcuts,
} from "../core/shortcuts";
import type { ShortcutAction, ShortcutMap } from "../core/types";

export const ShortcutsDialog: React.FC<{
  onClose: () => void;
  onUpdated: (next: ShortcutMap) => void;
}> = ({ onClose, onUpdated }) => {
  const t = useT();
  const titleId = useId();
  const modalRef = useRef<HTMLDivElement>(null);
  const [shortcuts, setShortcuts] = useState<ShortcutMap>(() => loadShortcuts());
  const [capturing, setCapturing] = useState<ShortcutAction | null>(null);

  useEffect(() => {
    const prevFocus = document.activeElement;
    const bodyBtn = modalRef.current?.querySelector<HTMLElement>(
      '.editor-modal__body button:not(:disabled), [tabindex="0"]'
    );
    const firstBtn =
      bodyBtn ?? modalRef.current?.querySelector<HTMLElement>("button:not(:disabled)");
    const focusNow = () => firstBtn?.focus();
    const rafId = typeof requestAnimationFrame === "function" ? requestAnimationFrame(focusNow) : 0;
    if (typeof requestAnimationFrame !== "function") {
      focusNow();
    }
    return () => {
      if (rafId && typeof cancelAnimationFrame === "function") {
        cancelAnimationFrame(rafId);
      }
      if (prevFocus instanceof HTMLElement && prevFocus.isConnected) {
        prevFocus.focus();
      }
    };
  }, []);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape" && capturing === null) {
        e.preventDefault();
        e.stopPropagation();
        onClose();
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [capturing, onClose]);

  const handleCaptureKey = (action: ShortcutAction, e: React.KeyboardEvent) => {
    e.preventDefault();
    e.stopPropagation();
    if (e.key === "Escape") {
      setCapturing(null);
      return;
    }
    const combo = eventToShortcutCombo(e.nativeEvent);
    if (!combo) return;
    const next = { ...shortcuts, [action]: combo };
    setShortcuts(next);
    saveShortcuts(next);
    onUpdated(next);
    setCapturing(null);
  };

  const handleReset = () => {
    const next = resetShortcuts();
    setShortcuts(next);
    onUpdated(next);
    setCapturing(null);
  };

  const handleModalKeyDown = (e: React.KeyboardEvent<HTMLDivElement>) => {
    if (e.key !== "Tab" || !modalRef.current) return;
    const items = Array.from(
      modalRef.current.querySelectorAll<HTMLElement>(
        'button:not(:disabled), input:not(:disabled), select:not(:disabled), textarea:not(:disabled), [tabindex="0"]'
      )
    );
    const first = items[0];
    const last = items[items.length - 1];
    if (!first || !last) return;
    if (e.shiftKey && document.activeElement === first) {
      e.preventDefault();
      last.focus();
    } else if (!e.shiftKey && document.activeElement === last) {
      e.preventDefault();
      first.focus();
    }
  };

  return (
    <div
      className="editor-modal-backdrop"
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div
        ref={modalRef}
        className="editor-modal"
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        onKeyDown={handleModalKeyDown}
      >
        <div className="editor-modal__header">
          <h2 id={titleId} className="editor-modal__title">
            <Keyboard size={16} />
            <span>{t("editor.shortcuts.title")}</span>
          </h2>
          <Button
            variant="ghost"
            size="xs"
            iconOnly
            onClick={onClose}
            aria-label={t("dialog.close")}
          >
            <X size={14} />
          </Button>
        </div>

        <div className="editor-modal__body">
          <div className="editor-shortcuts-list">
            {SHORTCUT_ORDER.map((action) => {
              const isRecording = capturing === action;
              return (
                <div key={action} className="editor-shortcut-row">
                  <span>{t(`editor.shortcut.${action}`)}</span>
                  <button
                    type="button"
                    className={`editor-kbd-btn ${isRecording ? "editor-kbd-btn--active" : ""}`}
                    onClick={() => setCapturing(action)}
                    onKeyDown={(e) => {
                      if (isRecording) handleCaptureKey(action, e);
                    }}
                  >
                    {isRecording ? t("editor.shortcuts.pressKey") : shortcuts[action]}
                  </button>
                </div>
              );
            })}
          </div>

          <div className="editor-modal__footer">
            <Button type="button" variant="ghost" size="sm" onClick={handleReset}>
              <RotateCcw size={13} />
              <span>{t("editor.shortcuts.reset")}</span>
            </Button>
            <Button type="button" variant="primary" size="sm" onClick={onClose}>
              {t("dialog.close")}
            </Button>
          </div>
        </div>
      </div>
    </div>
  );
};
