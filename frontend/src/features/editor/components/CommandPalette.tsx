import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Search } from "lucide-react";
import { useT } from "../../../lib/i18n";

export interface CommandPaletteItem {
  id: string;
  category: string;
  label: string;
  shortcut?: string;
  keywords?: string;
  disabled?: boolean;
  onRun: () => void;
}

export interface CommandPaletteProps {
  open: boolean;
  items: CommandPaletteItem[];
  onClose: () => void;
}

function suppressTrailingEnterActivation(): void {
  if (typeof window === "undefined") return;
  let cleaned = false;
  let timerId: ReturnType<typeof setTimeout> | null = null;
  const cleanup = () => {
    if (cleaned) return;
    cleaned = true;
    window.removeEventListener("keypress", onTrailingKey, true);
    window.removeEventListener("keyup", onTrailingKey, true);
    if (timerId !== null) {
      clearTimeout(timerId);
      timerId = null;
    }
  };
  const onTrailingKey = (ev: KeyboardEvent) => {
    if (ev.key !== "Enter") return;
    ev.preventDefault();
    ev.stopPropagation();
    if (ev.type === "keyup") {
      cleanup();
    }
  };
  window.addEventListener("keypress", onTrailingKey, true);
  window.addEventListener("keyup", onTrailingKey, true);
  timerId = setTimeout(cleanup, 150);
}

const CommandPaletteInner: React.FC<{
  items: CommandPaletteItem[];
  onClose: () => void;
}> = ({ items, onClose }) => {
  const t = useT();
  const inputRef = useRef<HTMLInputElement>(null);
  const [query, setQuery] = useState("");
  const [activeIdx, setActiveIdx] = useState(0);

  useEffect(() => {
    const id = requestAnimationFrame(() => inputRef.current?.focus());
    return () => cancelAnimationFrame(id);
  }, []);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return items;
    const terms = q.split(/\s+/).filter(Boolean);
    return items.filter((it) => {
      const hay = `${it.category} ${it.label} ${it.keywords ?? ""}`.toLowerCase();
      return terms.every((term) => hay.includes(term));
    });
  }, [items, query]);

  const clampedIdx =
    filtered.length === 0 ? -1 : Math.max(0, Math.min(filtered.length - 1, activeIdx));

  const handlePaletteKey = useCallback(
    (e: { key: string; preventDefault: () => void; stopPropagation: () => void }): boolean => {
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        onClose();
        return true;
      }
      if (e.key === "ArrowDown") {
        e.preventDefault();
        e.stopPropagation();
        setActiveIdx((i) => (filtered.length === 0 ? 0 : (i + 1) % filtered.length));
        return true;
      }
      if (e.key === "ArrowUp") {
        e.preventDefault();
        e.stopPropagation();
        setActiveIdx((i) =>
          filtered.length === 0 ? 0 : (i - 1 + filtered.length) % filtered.length
        );
        return true;
      }
      if (e.key === "Enter" && clampedIdx >= 0) {
        e.preventDefault();
        e.stopPropagation();
        const chosen = filtered[clampedIdx];
        if (chosen && !chosen.disabled) {
          suppressTrailingEnterActivation();
          onClose();
          chosen.onRun();
        }
        return true;
      }
      return false;
    },
    [filtered, clampedIdx, onClose]
  );

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.target === inputRef.current) return;
      handlePaletteKey(e);
    };
    window.addEventListener("keydown", onKeyDown, true);
    return () => window.removeEventListener("keydown", onKeyDown, true);
  }, [handlePaletteKey]);

  return (
    <div className="editor-cmdpalette-backdrop" role="presentation" onClick={onClose}>
      <div
        className="editor-cmdpalette"
        role="dialog"
        aria-modal="true"
        aria-label={t("editor.commandPalette.title")}
        data-testid="command-palette"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="editor-cmdpalette__search">
          <Search size={14} className="editor-cmdpalette__icon" />
          <input
            ref={inputRef}
            type="text"
            className="editor-cmdpalette__input"
            value={query}
            onChange={(e) => {
              setQuery(e.target.value);
              setActiveIdx(0);
            }}
            onKeyDown={(e) => {
              handlePaletteKey(e);
            }}
            placeholder={t("editor.commandPalette.placeholder")}
            aria-label={t("editor.commandPalette.placeholder")}
          />
          <kbd className="editor-cmdpalette__esc">ESC</kbd>
        </div>

        <div className="editor-cmdpalette__list" role="listbox">
          {filtered.length === 0 ? (
            <div className="editor-cmdpalette__empty">{t("editor.commandPalette.empty")}</div>
          ) : (
            filtered.map((item, idx) => {
              const isSelected = idx === clampedIdx;
              return (
                <button
                  key={item.id}
                  type="button"
                  role="option"
                  aria-selected={isSelected}
                  disabled={item.disabled}
                  className={`editor-cmdpalette__item ${isSelected ? "editor-cmdpalette__item--active" : ""}`}
                  onMouseEnter={() => setActiveIdx(idx)}
                  onClick={() => {
                    if (item.disabled) return;
                    onClose();
                    item.onRun();
                  }}
                >
                  <span className="editor-cmdpalette__cat">{item.category}</span>
                  <span className="editor-cmdpalette__label">{item.label}</span>
                  {item.shortcut && <kbd className="editor-cmdpalette__kbd">{item.shortcut}</kbd>}
                </button>
              );
            })
          )}
        </div>
      </div>
    </div>
  );
};

export const CommandPalette: React.FC<CommandPaletteProps> = ({ open, items, onClose }) => {
  if (!open) return null;
  return <CommandPaletteInner items={items} onClose={onClose} />;
};
