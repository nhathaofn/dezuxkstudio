import { pickStudioFile } from "./pickStudioFile";
import React, { useEffect, useRef, useState } from "react";
import {
  Bot,
  Grid,
  Image as ImageIcon,
  Layers,
  Loader2,
  Paintbrush,
  Plus,
  Save,
  Sparkles,
  Speech,
  Trash2,
  Upload,
  Wand2,
} from "lucide-react";
import { ActionMenu } from "../../components/ui/ActionMenu";
import { Badge } from "../../components/ui/Badge";
import { Button } from "../../components/ui/Button";
import { Dialog } from "../../components/ui/Dialog";
import {
  NodeTypes,
  StudioAssetKindValues,
  type StudioAsset,
  type StudioAssetKind,
  type StudioEpisodeDetailResult,
} from "../../contracts/generated";
import { useT } from "../../lib/i18n";
import {
  askAgentAboutMediaAsset,
  delegateStudioStageToAgent,
  isTextProviderConfigured,
} from "../agent/screenContext";
import { useProvidersStore } from "../providers/useProvidersStore";
import { useAgentUIHighlightStore } from "../agent/uiController";
import { useNodeSpec } from "../workflow/useNodeSpecs";
import { SignedStudioImage } from "./SignedStudioMedia";
import { useStudioStore } from "./useStudioStore";

const CreateReferenceDialog: React.FC<{
  projectId: string;
  defaultNum: number;
  busy: boolean;
  onCreated: (createdName: string) => void;
  onClose: () => void;
}> = ({ projectId, defaultNum, busy, onCreated, onClose }) => {
  const t = useT();
  const upsertAsset = useStudioStore((s) => s.upsertAsset);

  const [name, setName] = useState("");
  const [kind, setKind] = useState<StudioAssetKind>("character");
  const [codeTag, setCodeTag] = useState("");
  const [description, setDescription] = useState("");
  const [prompt, setPrompt] = useState("");
  const [voiceProvider, setVoiceProvider] = useState("");
  const [voiceId, setVoiceId] = useState("");
  const [voiceStyle, setVoiceStyle] = useState("");

  const dirty =
    name.trim().length > 0 ||
    codeTag.trim().length > 0 ||
    description.trim().length > 0 ||
    prompt.trim().length > 0;

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    const finalName = name.trim();
    if (!finalName) return;
    const ok = await upsertAsset({
      project_id: projectId,
      kind,
      name: finalName,
      ...(codeTag.trim() ? { code_tag: codeTag.trim() } : {}),
      description: description.trim(),
      prompt: prompt.trim(),
      ...(kind === "character"
        ? {
            voice_provider: voiceProvider.trim(),
            voice_id: voiceId.trim(),
            voice_style: voiceStyle.trim(),
          }
        : {}),
    });
    if (ok) {
      onCreated(finalName);
      onClose();
    }
  };

  return (
    <Dialog
      title={t("studio.assets.addModalTitle")}
      onClose={onClose}
      busy={busy}
      dirty={dirty}
      size="md"
      footer={(requestClose) => (
        <>
          <Button variant="ghost" size="sm" onClick={requestClose} disabled={busy}>
            {t("studio.modal.cancel")}
          </Button>
          <Button
            variant="primary"
            size="sm"
            onClick={handleSubmit}
            disabled={busy || name.trim().length === 0}
          >
            {busy ? <Loader2 size={13} className="animate-spin" /> : <Plus size={13} />}
            {t("studio.assets.addModalSubmit")}
          </Button>
        </>
      )}
    >
      <form className="studio-form-stack" onSubmit={handleSubmit}>
        <div className="form-group">
          <label className="field-label" htmlFor="studio-ref-create-name">
            {t("studio.assets.name")}
          </label>
          <input
            id="studio-ref-create-name"
            className="input-control"
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder={t("studio.assets.defaultName", { num: defaultNum })}
            autoFocus
            disabled={busy}
          />
        </div>

        <div className="studio-field-row">
          <div className="form-group">
            <label className="field-label" htmlFor="studio-ref-create-kind">
              {t("studio.assets.kind")}
            </label>
            <select
              id="studio-ref-create-kind"
              className="input-control"
              value={kind}
              onChange={(e) => setKind(e.target.value as StudioAssetKind)}
              disabled={busy}
            >
              {StudioAssetKindValues.map((k) => (
                <option key={k} value={k}>
                  {t(`studio.assets.kind.${k}`)}
                </option>
              ))}
            </select>
          </div>

          <div className="form-group">
            <label className="field-label" htmlFor="studio-ref-create-tag">
              {t("studio.assets.codeTag")}
            </label>
            <input
              id="studio-ref-create-tag"
              className="input-control"
              value={codeTag}
              onChange={(e) => setCodeTag(e.target.value)}
              placeholder="@Tag"
              disabled={busy}
            />
          </div>
        </div>

        <div className="form-group">
          <label className="field-label" htmlFor="studio-ref-create-prompt">
            {t("studio.assets.prompt")}
          </label>
          <textarea
            id="studio-ref-create-prompt"
            className="studio-textarea studio-textarea--compact"
            value={prompt}
            onChange={(e) => setPrompt(e.target.value)}
            placeholder={t("studio.assets.prompt")}
            disabled={busy}
          />
        </div>

        <div className="form-group">
          <label className="field-label" htmlFor="studio-ref-create-desc">
            {t("studio.assets.description")}
          </label>
          <input
            id="studio-ref-create-desc"
            className="input-control"
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            placeholder={t("studio.assets.description")}
            disabled={busy}
          />
        </div>

        {kind === "character" && (
          <details className="studio-voice-box">
            <summary className="studio-voice-box__summary">
              <span className="studio-voice-box__title">
                <Speech size={13} />
                <strong>{t("studio.voice.title")}</strong>
              </span>
            </summary>
            <div className="studio-voice-grid">
              <input
                className="input-control"
                value={voiceProvider}
                onChange={(e) => setVoiceProvider(e.target.value)}
                placeholder={t("studio.voice.provider")}
                aria-label={t("studio.voice.provider")}
                disabled={busy}
              />
              <input
                className="input-control"
                value={voiceId}
                onChange={(e) => setVoiceId(e.target.value)}
                placeholder={t("studio.voice.voiceId")}
                aria-label={t("studio.voice.voiceId")}
                disabled={busy}
              />
              <input
                className="input-control"
                value={voiceStyle}
                onChange={(e) => setVoiceStyle(e.target.value)}
                placeholder={t("studio.voice.style")}
                aria-label={t("studio.voice.style")}
                disabled={busy}
              />
            </div>
          </details>
        )}
      </form>
    </Dialog>
  );
};

const ReferenceAssetDetail: React.FC<{
  asset: StudioAsset;
  selected: boolean;
  busy: boolean;
  onToggleSelect: () => void;
}> = ({ asset, selected, busy, onToggleSelect }) => {
  const t = useT();
  const upsertAsset = useStudioStore((s) => s.upsertAsset);
  const uploadAssetImage = useStudioStore((s) => s.uploadAssetImage);
  const runStage = useStudioStore((s) => s.runStage);
  const activeEpisodeId = useStudioStore((s) => s.activeEpisodeId);
  const openVersionDrawer = useStudioStore((s) => s.openVersionDrawer);
  const openGridModal = useStudioStore((s) => s.openGridModal);
  const openMaskModal = useStudioStore((s) => s.openMaskModal);
  const cardRef = useRef<HTMLDivElement | null>(null);
  const studioTargetKind = useAgentUIHighlightStore((s) => s.studioTargetKind);
  const studioTargetIds = useAgentUIHighlightStore((s) => s.studioTargetIds);
  const studioFocusSeq = useAgentUIHighlightStore((s) => s.studioFocusSeq);
  const studioClearDraftSeq = useAgentUIHighlightStore((s) => s.studioClearDraftSeq);
  const isAgentFocused = studioTargetKind === "asset" && studioTargetIds.includes(asset.id);
  const isPrimaryTarget = studioTargetKind === "asset" && studioTargetIds[0] === asset.id;

  const [draft, setDraft] = useState<{
    name?: string;
    codeTag?: string;
    kind?: StudioAssetKind;
    description?: string;
    prompt?: string;
    voiceProvider?: string;
    voiceId?: string;
    voiceStyle?: string;
  }>({});

  useEffect(() => {
    if (studioClearDraftSeq > 0) setDraft({});
  }, [studioClearDraftSeq]);

  useEffect(() => {
    if (studioFocusSeq > 0 && isPrimaryTarget) {
      const el = cardRef.current;
      if (el && typeof el.scrollIntoView === "function") {
        el.scrollIntoView({ behavior: "smooth", block: "center" });
      }
    }
  }, [studioFocusSeq, isPrimaryTarget]);

  const name = draft.name ?? asset.name;
  const codeTag = draft.codeTag ?? asset.code_tag;
  const kind = draft.kind ?? asset.kind;
  const description = draft.description ?? asset.description;
  const prompt = draft.prompt ?? asset.prompt;
  const voiceProvider = draft.voiceProvider ?? asset.voice_provider ?? "";
  const voiceId = draft.voiceId ?? asset.voice_id ?? "";
  const voiceStyle = draft.voiceStyle ?? asset.voice_style ?? "";

  const handleUpload = async () => {
    const file = await pickStudioFile("image");
    if (!file) return;
    await uploadAssetImage(asset.id, file);
  };

  return (
    <div
      ref={cardRef}
      data-agent-card-id={asset.id}
      className={`studio-item-card ${selected ? "studio-item-card--selected" : ""} ${isAgentFocused ? "studio-item-card--agent-focus" : ""}`}
    >
      <div className="studio-item-head">
        <div className="studio-item-head-left">
          <input
            type="checkbox"
            checked={selected}
            onChange={onToggleSelect}
            aria-label={asset.name}
            title={t("studio.assets.batchSelect")}
          />
          <Badge>{t(`studio.assets.kind.${kind}`)}</Badge>
          <strong>{asset.code_tag}</strong>
          {isAgentFocused && (
            <Badge className="studio-agent-review-badge">{t("studio.common.agentReviewBadge")}</Badge>
          )}
        </div>
        <div className="studio-toolbar">
          <Button
            variant="ghost"
            size="sm"
            iconOnly
            onClick={() =>
              askAgentAboutMediaAsset({
                assetId: asset.primary_asset_id || undefined,
                filePath: asset.primary_path || undefined,
                fileName: asset.name,
              })
            }
            title={t("studio.common.askAgent")}
            aria-label={t("studio.common.askAgent")}
          >
            <Bot size={13} />
          </Button>
          <Button
            variant="ghost"
            size="sm"
            iconOnly
            onClick={() =>
              void upsertAsset({
                id: asset.id,
                project_id: asset.project_id,
                kind: asset.kind,
                name: asset.name,
                delete: true,
              })
            }
            disabled={busy}
            title={t("studio.common.delete")}
            aria-label={t("studio.common.delete")}
          >
            <Trash2 size={13} />
          </Button>
        </div>
      </div>

      <div className="studio-detail-hero">
        <div className="studio-media-frame studio-media-frame--detail">
          <SignedStudioImage
            assetId={asset.primary_asset_id}
            alt={asset.name}
            placeholder={t("studio.assets.noPreview")}
          />
        </div>

        <div className="studio-detail-hero__fields">
          <div className="form-group">
            <label className="field-label" htmlFor={`asset-name-${asset.id}`}>
              {t("studio.assets.name")}
            </label>
            <input
              id={`asset-name-${asset.id}`}
              className="input-control"
              value={name}
              onChange={(e) => setDraft((d) => ({ ...d, name: e.target.value }))}
              placeholder={t("studio.assets.name")}
              aria-label={t("studio.assets.name")}
              disabled={busy}
            />
          </div>

          <div className="studio-settings-pair">
            <div className="form-group">
              <label className="field-label" htmlFor={`asset-tag-${asset.id}`}>
                {t("studio.assets.codeTag")}
              </label>
              <input
                id={`asset-tag-${asset.id}`}
                className="input-control"
                value={codeTag}
                onChange={(e) => setDraft((d) => ({ ...d, codeTag: e.target.value }))}
                placeholder={t("studio.assets.codeTag")}
                aria-label={t("studio.assets.codeTag")}
                disabled={busy}
              />
            </div>
            <div className="form-group">
              <label className="field-label" htmlFor={`asset-kind-${asset.id}`}>
                {t("studio.assets.kind")}
              </label>
              <select
                id={`asset-kind-${asset.id}`}
                className="input-control"
                value={kind}
                onChange={(e) =>
                  setDraft((d) => ({ ...d, kind: e.target.value as StudioAssetKind }))
                }
                aria-label={t("studio.assets.kind")}
                disabled={busy}
              >
                {StudioAssetKindValues.map((k) => (
                  <option key={k} value={k}>
                    {t(`studio.assets.kind.${k}`)}
                  </option>
                ))}
              </select>
            </div>
          </div>

          <div className="form-group">
            <label className="field-label" htmlFor={`asset-desc-${asset.id}`}>
              {t("studio.assets.description")}
            </label>
            <input
              id={`asset-desc-${asset.id}`}
              className="input-control"
              value={description}
              onChange={(e) => setDraft((d) => ({ ...d, description: e.target.value }))}
              placeholder={t("studio.assets.description")}
              aria-label={t("studio.assets.description")}
              disabled={busy}
            />
          </div>
        </div>
      </div>

      <div className="form-group">
        <label className="field-label" htmlFor={`asset-prompt-${asset.id}`}>
          {t("studio.assets.prompt")}
        </label>
        <textarea
          id={`asset-prompt-${asset.id}`}
          className="studio-textarea studio-textarea--compact"
          value={prompt}
          onChange={(e) => setDraft((d) => ({ ...d, prompt: e.target.value }))}
          placeholder={t("studio.assets.prompt")}
          aria-label={t("studio.assets.prompt")}
          disabled={busy}
        />
      </div>

      {kind === "character" && (
        <details className="studio-voice-box">
          <summary className="studio-voice-box__summary">
            <span className="studio-voice-box__title">
              <Speech size={13} />
              <strong>{t("studio.voice.title")}</strong>
            </span>
            {voiceId && <span className="studio-voice-box__badge">{voiceId}</span>}
          </summary>
          <div className="studio-voice-grid">
            <input
              className="input-control"
              value={voiceProvider}
              onChange={(e) => setDraft((d) => ({ ...d, voiceProvider: e.target.value }))}
              placeholder={t("studio.voice.provider")}
              aria-label={t("studio.voice.provider")}
              disabled={busy}
            />
            <input
              className="input-control"
              value={voiceId}
              onChange={(e) => setDraft((d) => ({ ...d, voiceId: e.target.value }))}
              placeholder={t("studio.voice.voiceId")}
              aria-label={t("studio.voice.voiceId")}
              disabled={busy}
            />
            <input
              className="input-control"
              value={voiceStyle}
              onChange={(e) => setDraft((d) => ({ ...d, voiceStyle: e.target.value }))}
              placeholder={t("studio.voice.style")}
              aria-label={t("studio.voice.style")}
              disabled={busy}
            />
          </div>
        </details>
      )}

      <div className="studio-card-footer">
        <Button
          variant="secondary"
          size="sm"
          onClick={async () => {
            const ok = await upsertAsset({
              id: asset.id,
              project_id: asset.project_id,
              kind,
              name,
              code_tag: codeTag,
              description,
              prompt,
              primary_asset_id: asset.primary_asset_id,
              primary_path: asset.primary_path,
              voice_provider: voiceProvider.trim(),
              voice_id: voiceId.trim(),
              voice_style: voiceStyle.trim(),
            });
            if (ok) setDraft({});
          }}
          disabled={busy || !name.trim()}
        >
          <Save size={13} />
          {t("studio.common.save")}
        </Button>
        <Button
          variant="primary"
          size="sm"
          onClick={() => void runStage("generate_assets", { asset_ids: [asset.id], force: true })}
          disabled={busy}
        >
          <ImageIcon size={13} />
          {t("studio.assets.genSheet")}
        </Button>
        <ActionMenu label={t("studio.common.moreActions")} className="studio-card-footer__menu">
          <Button variant="ghost" size="sm" onClick={handleUpload} disabled={busy}>
            <Upload size={13} />
            {t("studio.assets.uploadImage")}
          </Button>
          <Button
            variant="ghost"
            size="sm"
            onClick={() =>
              openVersionDrawer({
                projectId: asset.project_id,
                episodeId: activeEpisodeId ?? undefined,
                targetKind: "asset",
                targetId: asset.id,
                label: asset.name,
                mediaPath: asset.primary_path,
                mediaAssetId: asset.primary_asset_id,
                promptExpected: prompt,
              })
            }
            disabled={busy}
          >
            <Layers size={13} />
            {t("studio.versions.button")}
          </Button>
          {asset.primary_path && (
            <>
              <Button
                variant="ghost"
                size="sm"
                onClick={() =>
                  openGridModal({
                    projectId: asset.project_id,
                    episodeId: activeEpisodeId ?? undefined,
                    targetKind: "asset",
                    targetId: asset.id,
                    imagePath: asset.primary_path,
                    assetId: asset.primary_asset_id,
                  })
                }
                disabled={busy}
              >
                <Grid size={13} />
                {t("studio.gridSplit.button")}
              </Button>
              <Button
                variant="ghost"
                size="sm"
                onClick={() =>
                  openMaskModal({
                    projectId: asset.project_id,
                    episodeId: activeEpisodeId ?? undefined,
                    targetKind: "asset",
                    targetId: asset.id,
                    imagePath: asset.primary_path,
                    assetId: asset.primary_asset_id,
                    defaultPrompt: prompt,
                  })
                }
                disabled={busy}
              >
                <Paintbrush size={13} />
                {t("studio.maskEdit.button")}
              </Button>
            </>
          )}
        </ActionMenu>
      </div>
    </div>
  );
};

export const AssetsStagePanel: React.FC<{
  detail: StudioEpisodeDetailResult;
  textModel: string;
  imageModel: string;
}> = ({ detail, textModel, imageModel }) => {
  const t = useT();
  const extractSpec = useNodeSpec(NodeTypes.EXTRACT_ASSETS);
  const runStage = useStudioStore((s) => s.runStage);
  const enqueueBatch = useStudioStore((s) => s.enqueueBatch);
  const runningStage = useStudioStore((s) => s.runningStage);
  const saving = useStudioStore((s) => s.saving);
  const selectedAssetIds = useStudioStore((s) => s.selectedAssetIds);
  const toggleSelected = useStudioStore((s) => s.toggleSelectedAssetId);

  const [selectedAssetId, setSelectedAssetId] = useState<string | null>(null);
  const [showCreateDialog, setShowCreateDialog] = useState(false);

  const busy = saving || runningStage !== null;
  const providerDefaults = useProvidersStore((s) => s.defaults);
  const hasTextProvider = isTextProviderConfigured(providerDefaults, textModel);

  const activeAsset =
    detail.assets.find((a) => a.id === selectedAssetId) ?? detail.assets[0] ?? null;

  const handleExtractAssets = async () => {
    if (!hasTextProvider) {
      delegateStudioStageToAgent({
        projectId: detail.project.id,
        episodeId: detail.episode.id,
        stage: "extract_assets",
        prompt: t("studio.agentDelegate.extractAssets", {
          episodeId: detail.episode.id,
          projectId: detail.project.id,
        }),
      });
      return;
    }
    await runStage("extract_assets", textModel ? { model: textModel } : {});
  };

  return (
    <div className="studio-form-stack">
      <div className="studio-stage-header">
        <h2 className="studio-stage-title">{t("studio.assets.title")}</h2>
        <div className="studio-toolbar">
          <Button
            variant="secondary"
            size="sm"
            onClick={() => void handleExtractAssets()}
            disabled={
              busy ||
              (!detail.normalized_script &&
                (hasTextProvider || (detail.raw_script ?? "").trim() === ""))
            }
            title={!hasTextProvider ? t("studio.agentDelegate.tooltip") : extractSpec?.description}
          >
            {runningStage === "extract_assets" ? (
              <Loader2 size={13} className="animate-spin" />
            ) : (
              <Sparkles size={13} />
            )}
            {t("studio.assets.extract")}
          </Button>
          <Button
            variant="primary"
            size="sm"
            onClick={() =>
              void enqueueBatch({
                stage: "generate_assets",
                ...(imageModel ? { model: imageModel } : {}),
              })
            }
            disabled={busy || detail.assets.length === 0}
          >
            {runningStage === "generate_assets" ? (
              <Loader2 size={13} className="animate-spin" />
            ) : (
              <Wand2 size={13} />
            )}
            {t("studio.assets.generateAll")}
          </Button>
          <Button
            variant="secondary"
            size="sm"
            onClick={() => setShowCreateDialog(true)}
            disabled={busy}
          >
            <Plus size={13} />
            {t("studio.assets.addAsset")}
          </Button>
        </div>
      </div>

      {detail.assets.length === 0 ? (
        <div className="studio-empty-state">
          <Layers size={28} />
          <p>{t("studio.assets.empty")}</p>
          <Button
            variant="primary"
            size="sm"
            onClick={() => setShowCreateDialog(true)}
            disabled={busy}
          >
            <Plus size={13} />
            {t("studio.assets.addAsset")}
          </Button>
        </div>
      ) : (
        <div className="studio-split-view studio-split-view--assets">
          <div className="studio-split-list studio-ref-list" aria-label={t("studio.assets.title")}>
            <div className="studio-ref-list__head">
              <span className="studio-sidebar-title">
                {t("studio.assets.listTitle", { count: detail.assets.length })}
              </span>
            </div>
            {detail.assets.map((asset) => {
              const isActive = activeAsset?.id === asset.id;
              const isChecked = selectedAssetIds.includes(asset.id);
              return (
                <div
                  key={asset.id}
                  className={`studio-ref-card${isActive ? " studio-ref-card--active" : ""}${
                    isChecked ? " studio-ref-card--checked" : ""
                  }`}
                >
                  <input
                    type="checkbox"
                    checked={isChecked}
                    onChange={() => toggleSelected(asset.id)}
                    aria-label={asset.name}
                    title={t("studio.assets.batchSelect")}
                  />
                  <button
                    type="button"
                    className="studio-ref-card__btn"
                    onClick={() => setSelectedAssetId(asset.id)}
                  >
                    <div className="studio-ref-card__thumb">
                      <SignedStudioImage
                        assetId={asset.primary_asset_id}
                        alt={asset.name}
                        placeholder="—"
                      />
                    </div>
                    <div className="studio-ref-card__info">
                      <span className="studio-ref-card__name">{asset.name}</span>
                      <div className="studio-ref-card__meta">
                        <Badge>{t(`studio.assets.kind.${asset.kind}`)}</Badge>
                        {asset.code_tag && (
                          <span className="studio-ref-card__tag">{asset.code_tag}</span>
                        )}
                      </div>
                    </div>
                  </button>
                </div>
              );
            })}
          </div>

          <div className="studio-split-detail">
            {activeAsset ? (
              <ReferenceAssetDetail
                key={activeAsset.id}
                asset={activeAsset}
                selected={selectedAssetIds.includes(activeAsset.id)}
                busy={busy}
                onToggleSelect={() => toggleSelected(activeAsset.id)}
              />
            ) : (
              <div className="studio-empty-state">
                <Layers size={24} />
                <p>{t("studio.assets.selectHint")}</p>
              </div>
            )}
          </div>
        </div>
      )}

      {showCreateDialog && (
        <CreateReferenceDialog
          projectId={detail.project.id}
          defaultNum={detail.assets.length + 1}
          busy={busy}
          onCreated={(createdName) => {
            const created = useStudioStore
              .getState()
              .episodeDetail?.assets.find((a) => a.name === createdName);
            if (created) setSelectedAssetId(created.id);
          }}
          onClose={() => setShowCreateDialog(false)}
        />
      )}
    </div>
  );
};
