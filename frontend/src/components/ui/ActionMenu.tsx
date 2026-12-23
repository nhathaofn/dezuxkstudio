import React, { useEffect, useRef } from "react";
import { MoreHorizontal } from "lucide-react";

export interface ActionMenuProps {
  label: string;
  align?: "left" | "right";
  children: React.ReactNode;
  className?: string;
}

/**
 * Compact overflow menu backed by native `<details>` so secondary card/toolbar
 * actions collapse cleanly visually while remaining present in static markup.
 */
export const ActionMenu: React.FC<ActionMenuProps> = ({
  label,
  align = "right",
  children,
  className = "",
}) => {
  const ref = useRef<HTMLDetailsElement>(null);

  useEffect(() => {
    const el = ref.current;
    if (!el) return;

    const handleDocPointerDown = (e: PointerEvent) => {
      if (el.open && e.target instanceof Node && !el.contains(e.target)) {
        el.open = false;
      }
    };

    const handleKeyDown = (e: KeyboardEvent) => {
      if (el.open && e.key === "Escape") {
        el.open = false;
        const summary = el.querySelector("summary");
        if (summary instanceof HTMLElement) summary.focus();
      }
    };

    document.addEventListener("pointerdown", handleDocPointerDown);
    document.addEventListener("keydown", handleKeyDown);
    return () => {
      document.removeEventListener("pointerdown", handleDocPointerDown);
      document.removeEventListener("keydown", handleKeyDown);
    };
  }, []);

  const closeMenu = () => {
    if (ref.current) ref.current.open = false;
  };

  return (
    <details
      ref={ref}
      className={`ds-action-menu ds-action-menu--${align}${className ? ` ${className}` : ""}`}
    >
      <summary
        className="ds-button ds-button--ghost ds-button--sm ds-button--icon ds-action-menu__trigger"
        title={label}
        aria-label={label}
      >
        <MoreHorizontal size={14} />
      </summary>
      <div className="ds-action-menu__popover" role="menu" onClick={closeMenu}>
        {children}
      </div>
    </details>
  );
};
