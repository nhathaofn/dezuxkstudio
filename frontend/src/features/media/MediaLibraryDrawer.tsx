import React, { useEffect, useRef, useState } from "react";
import { useInRouterContext, useNavigate } from "react-router-dom";
import {
  Bot,
  FileAudio,
  Film,
  FolderArchive,
  Image as ImageIcon,
  Loader2,
  RefreshCw,
  Search,
  Sparkles,
  Trash2,
  X,
} from "lucide-react";
import { Badge } from "../../components/ui/Badge";
import { Button } from "../../components/ui/Button";
import { Dialog } from "../../components/ui/Dialog";
import { ErrorText } from "../../components/ui/ErrorText";
import { SegmentedControl } from "../../components/ui/SegmentedControl";
import { VirtualList } from "../../components/ui/VirtualList";
import type { MediaAssetItem } from "../../contracts/generated";
import { useSignedMediaURL } from "../../lib/hooks/useSignedMediaURL";
import { mediaBasename } from "../../lib/rtClient/media";
import { toActionError } from "../../lib/rtClient/errors";
import { isMessageKey, useT } from "../../lib/i18n";
import { askAgentAboutMediaAsset } from "../agent/screenContext";
import { useMediaLibraryStore } from "./useMediaLibraryStore";

function safeRevokeObjectURL(url: string | null | undefined): void {
  if (!url || typeof URL === "undefined" || typeof URL.revokeObjectURL !== "function") return;
  try {
    URL.revokeObjectURL(url);
  } catch (_err) {
    void _err;
  }
}

function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return "0 B";
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

const RouterNavigateBridge: React.FC<{
  navRef: React.MutableRefObject<((path: string, opts?: { state?: unknown }) => void) | null>;
}> = ({ navRef }) => {
  const navigate = useNavigate();
  useEffect(() => {
    navRef.current = navigate;
  }, [navigate, navRef]);
  return null;
};

const MediaAssetPreview: React.FC<{
  asset: MediaAssetItem;
  registerObjectURL?: (url: string) => void;
}> = ({ asset, registerObjectURL }) => {
  const { url, loading, handleMediaError, mediaRef } = useSignedMediaURL(asset.id, "preview");

  const previewUrlsRef = useRef<Set<string>>(new Set());
  useEffect(() => {
    const urls = previewUrlsRef.current;
    return () => {
      urls.forEach((u) => {
        safeRevokeObjectURL(u);
      });
      urls.clear();
    };
  }, [asset.id]);

  useEffect(() => {
    if (url && url.startsWith("blob:")) {
      previewUrlsRef.current.add(url);
      registerObjectURL?.(url);
    }
  }, [url, registerObjectURL]);

  const isImg = asset.kind === "image" || asset.mime_type.startsWith("image/");
  const isVid = asset.kind === "video" || asset.mime_type.startsWith("video/");
  const isAud = asset.kind === "audio" || asset.mime_type.startsWith("audio/");

  useEffect(() => {
    if (!isVid || !url) return;
    const vidEl = mediaRef.current as HTMLVideoElement | null;
    return () => {
      if (!vidEl) return;
      try {
        vidEl.pause();
        vidEl.removeAttribute("src");
        vidEl.load();
      } catch {
        // ignore non-DOM test cleanup
      }
    };
  }, [isVid, mediaRef, asset.id, url]);

  if (loading && !url) {
    return (
      <div className="media-drawer-thumb media-drawer-thumb--placeholder">
        <Loader2 size={16} className="animate-spin" />
      </div>
    );
  }

  if (url && isImg) {
    return (
      <img
        src={url}
        alt={mediaBasename(asset.file_path)}
        onError={handleMediaError}
        className="media-drawer-thumb"
      />
    );
  }

  if (url && isVid) {
    return (
      <video
        ref={mediaRef as React.RefObject<HTMLVideoElement>}
        src={url}
        muted
        playsInline
        onError={handleMediaError}
        className="media-drawer-thumb"
      />
    );
  }

  const FallbackIcon = isVid ? Film : isAud ? FileAudio : ImageIcon;

  return (
    <div className="media-drawer-thumb media-drawer-thumb--placeholder">
      <FallbackIcon size={20} />
    </div>
  );
};

export const MediaLibraryDrawer: React.FC = () => {
  const t = useT();
  const inRouter = useInRouterContext();
  const navRef = useRef<((path: string, opts?: { state?: unknown }) => void) | null>(null);

  const drawerOpen = useMediaLibraryStore((s) => s.drawerOpen);
  const assets = useMediaLibraryStore((s) => s.assets);
  const total = useMediaLibraryStore((s) => s.total);
  const loading = useMediaLibraryStore((s) => s.loading);
  const deletingId = useMediaLibraryStore((s) => s.deletingId);
  const error = useMediaLibraryStore((s) => s.error);
  const kindFilter = useMediaLibraryStore((s) => s.kindFilter);
  const searchQuery = useMediaLibraryStore((s) => s.searchQuery);
  const closeDrawer = useMediaLibraryStore((s) => s.closeDrawer);
  const setKindFilter = useMediaLibraryStore((s) => s.setKindFilter);
  const setSearchQuery = useMediaLibraryStore((s) => s.setSearchQuery);
  const fetchAssets = useMediaLibraryStore((s) => s.fetchAssets);
  const deleteAsset = useMediaLibraryStore((s) => s.deleteAsset);

  const [pendingDelete, setPendingDelete] = useState<MediaAssetItem | null>(null);
  const [deleteDiskFile, setDeleteDiskFile] = useState(false);

  const drawerObjectURLsRef = useRef<Map<string, string>>(new Map());
  useEffect(() => {
    const urlsMap = drawerObjectURLsRef.current;
    return () => {
      urlsMap.forEach((u) => {
        safeRevokeObjectURL(u);
      });
      urlsMap.clear();
    };
  }, []);

  const handleConfirmDelete = async () => {
    if (!pendingDelete) return;
    const targetId = pendingDelete.id;
    const existing = drawerObjectURLsRef.current.get(targetId);
    if (existing) {
      safeRevokeObjectURL(existing);
      drawerObjectURLsRef.current.delete(targetId);
    }
    try {
      await deleteAsset(targetId, deleteDiskFile);
      setPendingDelete(null);
      setDeleteDiskFile(false);
    } catch {
      // Error surfaced via store.error banner inside drawer
    }
  };

  if (!drawerOpen) return null;

  const handleSendToWatermark = (asset: MediaAssetItem) => {
    if (navRef.current) {
      navRef.current("/watermark", {
        state: { asset_id: asset.id, path: asset.file_path },
      });
      closeDrawer();
    }
  };

  const handleSendToEditor = (asset: MediaAssetItem) => {
    if (navRef.current) {
      navRef.current("/editor", {
        state: { importAssetIds: [asset.id] },
      });
      closeDrawer();
    }
  };

  const handleAskAgent = (asset: MediaAssetItem) => {
    askAgentAboutMediaAsset({
      assetId: asset.id,
      filePath: asset.file_path,
      mimeType: asset.mime_type,
    });
  };

  const kinds: Array<{ id: string; label: string }> = [
    { id: "", label: t("media.filter.all") },
    { id: "image", label: t("media.filter.images") },
    { id: "video", label: t("media.filter.videos") },
    { id: "audio", label: t("media.filter.audio") },
  ];

  return (
    <aside className="media-drawer" aria-label={t("media.library.title")}>
      {inRouter && <RouterNavigateBridge navRef={navRef} />}

      {/* Header */}
      <div className="agent-drawer__header">
        <div className="agent-drawer__title-group">
          <FolderArchive size={16} className="agent-drawer__icon" />
          <h2 className="agent-drawer__title">{t("media.library.title")}</h2>
          <Badge>{total}</Badge>
        </div>

        <div className="agent-drawer__actions">
          <Button
            variant="ghost"
            size="sm"
            iconOnly
            onClick={() => void fetchAssets()}
            disabled={loading}
            title={t("media.action.refresh")}
            aria-label={t("media.action.refresh")}
          >
            <RefreshCw size={13} className={loading ? "animate-spin" : ""} />
          </Button>
          <Button
            variant="ghost"
            size="sm"
            iconOnly
            onClick={closeDrawer}
            title={t("tools.cancel")}
            aria-label={t("tools.cancel")}
          >
            <X size={14} />
          </Button>
        </div>
      </div>

      {/* Search and Filter */}
      <div className="media-drawer__toolbar">
        <div className="media-drawer__search-wrap">
          <Search size={13} className="media-drawer__search-icon" />
          <input
            type="text"
            className="input-control media-drawer__search-input"
            placeholder={t("media.search.placeholder")}
            value={searchQuery}
            onChange={(e) => setSearchQuery(e.target.value)}
          />
        </div>

        <SegmentedControl
          size="xs"
          fullWidth
          value={kindFilter}
          onChange={setKindFilter}
          ariaLabel={t("media.library.title")}
          options={kinds.map((k) => ({ value: k.id, label: k.label }))}
        />

        {error && (
          <div className="alert-box alert-box--error">
            <ErrorText error={toActionError(error)} />
          </div>
        )}
      </div>

      {/* Assets List */}
      <div className="media-drawer__list-wrap">
        {loading && assets.length === 0 && (
          <div className="media-drawer__loading">
            <Loader2 size={16} className="animate-spin" />
            <span>{t("media.loading")}</span>
          </div>
        )}

        {!loading && assets.length === 0 && (
          <div className="media-drawer__empty">
            <FolderArchive size={28} />
            <div className="media-drawer__empty-title">{t("media.empty.title")}</div>
            <div className="media-drawer__empty-desc">{t("media.empty.desc")}</div>
          </div>
        )}

        {assets.length > 0 && (
          <VirtualList
            items={assets}
            height="100%"
            itemHeight={80}
            getItemKey={(asset) => asset.id}
            className="media-library-virtual-list"
            renderItem={(asset) => (
              <div key={asset.id} className="media-drawer-item">
                <MediaAssetPreview
                  asset={asset}
                  registerObjectURL={(u) => drawerObjectURLsRef.current.set(asset.id, u)}
                />

                <div className="media-drawer-item__meta">
                  <div className="media-drawer-item__name" title={asset.file_path}>
                    {mediaBasename(asset.file_path)}
                  </div>
                  <div className="media-drawer-item__info">
                    {(() => {
                      const kindKey = `editor.clipKind.${asset.kind}`;
                      return <span>{isMessageKey(kindKey) ? t(kindKey) : asset.kind}</span>;
                    })()}
                    <span>•</span>
                    <span>{formatBytes(asset.size_bytes)}</span>
                  </div>
                </div>

                <div className="media-drawer-item__actions">
                  {(asset.kind === "video" ||
                    asset.kind === "audio" ||
                    asset.kind === "image" ||
                    asset.mime_type.startsWith("video/") ||
                    asset.mime_type.startsWith("audio/") ||
                    asset.mime_type.startsWith("image/")) && (
                    <Button
                      variant="ghost"
                      size="xs"
                      iconOnly
                      onClick={() => handleSendToEditor(asset)}
                      title={t("cross.sendToEditor")}
                      aria-label={t("cross.sendToEditor")}
                    >
                      <Film size={12} />
                    </Button>
                  )}

                  {(asset.kind === "image" || asset.mime_type.startsWith("image/")) && (
                    <Button
                      variant="ghost"
                      size="xs"
                      iconOnly
                      onClick={() => handleSendToWatermark(asset)}
                      title={t("cross.sendToWatermark")}
                      aria-label={t("cross.sendToWatermark")}
                    >
                      <Sparkles size={12} />
                    </Button>
                  )}

                  <Button
                    variant="ghost"
                    size="xs"
                    iconOnly
                    onClick={() => handleAskAgent(asset)}
                    title={t("cross.askAgent")}
                    aria-label={t("cross.askAgent")}
                  >
                    <Bot size={12} />
                  </Button>

                  <Button
                    variant="ghost"
                    size="xs"
                    iconOnly
                    onClick={() => {
                      setDeleteDiskFile(false);
                      setPendingDelete(asset);
                    }}
                    disabled={deletingId === asset.id}
                    title={t("tools.delete")}
                    aria-label={t("tools.delete")}
                  >
                    {deletingId === asset.id ? (
                      <Loader2 size={12} className="animate-spin" />
                    ) : (
                      <Trash2 size={12} />
                    )}
                  </Button>
                </div>
              </div>
            )}
          />
        )}
      </div>

      {pendingDelete && (
        <Dialog
          size="sm"
          title={t("media.deleteConfirm.title")}
          busy={deletingId === pendingDelete.id}
          onClose={() => {
            setPendingDelete(null);
            setDeleteDiskFile(false);
          }}
          footer={(requestClose) => (
            <div className="media-drawer__dialog-actions">
              <Button size="sm" onClick={requestClose} disabled={deletingId === pendingDelete.id}>
                {t("tools.cancel")}
              </Button>
              <Button
                size="sm"
                variant="danger"
                disabled={deletingId === pendingDelete.id}
                onClick={() => void handleConfirmDelete()}
              >
                {t("tools.delete")}
              </Button>
            </div>
          )}
        >
          <p className="media-drawer__dialog-desc">
            {t("media.deleteConfirm.desc", { name: mediaBasename(pendingDelete.file_path) })}
          </p>
          <label className="media-drawer__dialog-checkbox">
            <input
              type="checkbox"
              checked={deleteDiskFile}
              onChange={(e) => setDeleteDiskFile(e.target.checked)}
            />
            <span>{t("media.deleteConfirm.deleteDisk")}</span>
          </label>
        </Dialog>
      )}
    </aside>
  );
};

export default MediaLibraryDrawer;
