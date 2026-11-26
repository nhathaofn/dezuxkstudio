import React from "react";
import type { LucideIcon } from "lucide-react";

interface CardProps {
  icon: LucideIcon;
  title: string;
  subtitle?: string;
  actions?: React.ReactNode;
  footer?: React.ReactNode;
  footerSplit?: boolean;
  scrollableBody?: boolean;
  wide?: boolean;
  className?: string;
  children?: React.ReactNode;
}

/** Standard content card: icon + title row, optional subtitle, header actions, and sticky footer. */
export const Card: React.FC<CardProps> = ({
  icon: Icon,
  title,
  subtitle,
  actions,
  footer,
  footerSplit = false,
  scrollableBody = false,
  wide,
  className,
  children,
}) => (
  <section
    className={`system-card${wide ? " system-card--wide" : ""}${className ? ` ${className}` : ""}`}
  >
    <div className="card-header-row">
      <div className="card-title">
        <Icon size={17} className="card-title__icon" />
        <h2>{title}</h2>
      </div>
      {actions && <div className="card-actions-row">{actions}</div>}
    </div>
    {subtitle && <p className="subtitle">{subtitle}</p>}
    {scrollableBody ? <div className="card-body-scroll">{children}</div> : children}
    {footer && (
      <div className={`card-footer${footerSplit ? " card-footer--split" : ""}`}>{footer}</div>
    )}
  </section>
);
