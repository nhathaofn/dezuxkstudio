import React from "react";
import { useT } from "../../lib/i18n";

export interface LoadingSkeletonProps {
  variant?: "card" | "grid" | "workspace";
}

export const LoadingSkeleton: React.FC<LoadingSkeletonProps> = ({ variant = "card" }) => {
  const t = useT();
  const label = t("app.loading");

  if (variant === "grid") {
    return (
      <div className="ds-skeleton-grid" role="status" aria-busy="true" aria-label={label}>
        <span className="sr-only">{label}</span>
        {[0, 1, 2].map((i) => (
          <div key={i} className="ds-skeleton-card">
            <div className="ds-skeleton-block ds-skeleton-block--media" />
            <div className="ds-skeleton-block ds-skeleton-block--title" />
            <div className="ds-skeleton-block ds-skeleton-block--line" />
          </div>
        ))}
      </div>
    );
  }

  if (variant === "workspace") {
    return (
      <div className="ds-skeleton-workspace" role="status" aria-busy="true" aria-label={label}>
        <span className="sr-only">{label}</span>
        <div className="ds-skeleton-block ds-skeleton-block--heading" />
        <div className="ds-skeleton-workspace__panes">
          <div className="ds-skeleton-card">
            <div className="ds-skeleton-block ds-skeleton-block--title" />
            <div className="ds-skeleton-block ds-skeleton-block--line" />
            <div className="ds-skeleton-block ds-skeleton-block--line-short" />
            <div className="ds-skeleton-block ds-skeleton-block--input" />
          </div>
          <div className="ds-skeleton-card">
            <div className="ds-skeleton-block ds-skeleton-block--media" />
            <div className="ds-skeleton-block ds-skeleton-block--line" />
          </div>
        </div>
      </div>
    );
  }

  return (
    <div className="system-card ds-skeleton-card" role="status" aria-busy="true" aria-label={label}>
      <span className="sr-only">{label}</span>
      <div className="ds-skeleton-block ds-skeleton-block--title" />
      <div className="ds-skeleton-block ds-skeleton-block--line" />
      <div className="ds-skeleton-block ds-skeleton-block--line-short" />
    </div>
  );
};
