import React from "react";
import { DownloadCloud, ExternalLink } from "lucide-react";
import { Button } from "../../components/ui/Button";
import { Card } from "../../components/ui/Card";
import { ErrorText } from "../../components/ui/ErrorText";
import { openExternal } from "../../lib/bridge";
import { useT } from "../../lib/i18n";
import { useSystemStore } from "./useSystemStore";

export const UpdateCard: React.FC = () => {
  const t = useT();
  const update = useSystemStore((s) => s.update);
  const error = useSystemStore((s) => s.updateError);
  const checking = useSystemStore((s) => s.checkingUpdate);
  const check = useSystemStore((s) => s.checkUpdate);

  return (
    <Card
      icon={DownloadCloud}
      title={t("update.title")}
      actions={
        <Button size="sm" onClick={() => void check()} disabled={checking}>
          {checking ? t("update.checking") : t("update.check")}
        </Button>
      }
    >
      {update && !update.available && (
        <div className="update-status-row">
          <span className="update-status-tag">
            ✓ {t("update.upToDate", { version: update.current_version })}
          </span>
        </div>
      )}
      {update?.available && (
        <div className="row row--wrap">
          <strong>{t("update.available", { version: update.latest_version })}</strong>
          {update.release_url && (
            <Button variant="primary" size="sm" onClick={() => openExternal(update.release_url)}>
              <ExternalLink size={13} /> {t("update.open")}
            </Button>
          )}
        </div>
      )}
      <ErrorText error={error} />
    </Card>
  );
};
