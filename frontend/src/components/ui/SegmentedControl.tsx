import React from "react";

export interface SegmentedOption<T extends string> {
  value: T;
  label: React.ReactNode;
  icon?: React.ReactNode;
  title?: string;
  disabled?: boolean;
}

export interface SegmentedControlProps<T extends string> {
  value: T;
  options: ReadonlyArray<SegmentedOption<T>>;
  onChange: (value: T) => void;
  ariaLabel: string;
  size?: "xs" | "sm";
  role?: "tablist" | "group";
  fullWidth?: boolean;
  className?: string;
}

export function SegmentedControl<T extends string>({
  value,
  options,
  onChange,
  ariaLabel,
  size = "sm",
  role = "group",
  fullWidth = false,
  className = "",
}: SegmentedControlProps<T>) {
  const isTablist = role === "tablist";
  return (
    <div
      className={`ds-segmented ds-segmented--${size}${fullWidth ? " ds-segmented--full" : ""}${className ? ` ${className}` : ""}`}
      role={role}
      aria-label={ariaLabel}
    >
      {options.map((opt) => {
        const selected = opt.value === value;
        return (
          <button
            key={opt.value}
            type="button"
            role={isTablist ? "tab" : undefined}
            aria-selected={isTablist ? selected : undefined}
            aria-pressed={!isTablist ? selected : undefined}
            disabled={opt.disabled}
            title={opt.title}
            className={`ds-segmented__item${selected ? " is-active" : ""}`}
            onClick={() => onChange(opt.value)}
          >
            {opt.icon}
            <span>{opt.label}</span>
          </button>
        );
      })}
    </div>
  );
}
