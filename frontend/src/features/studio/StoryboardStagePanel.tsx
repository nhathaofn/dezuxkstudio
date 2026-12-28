import { pickStudioFile } from "./pickStudioFile";
import React, { useEffect, useRef, useState } from "react";
import {
  ArrowDown,
  ArrowUp,
  Clapperboard,
  Grid,
  Image as ImageIcon,
  Layers,
  Loader2,
  Paintbrush,
  Plus,
  Save,
  Sparkles,
  Trash2,
  Upload,
  Wand2,
} from "lucide-react";
import { ActionMenu } from "../../components/ui/ActionMenu";
import { Badge } from "../../components/ui/Badge";
import { Button } from "../../components/ui/Button";
import {
  NodeTypes,
  StudioShotModeValues,
  type StudioDialogueLine,
  type StudioEpisodeDetailResult,
  type StudioShot,
  type StudioShotMode,
} from "../../contracts/generated";
import { isMessageKey, useT } from "../../lib/i18n";
import { delegateStudioStageToAgent, isTextProviderConfigured } from "../agent/screenContext";
import { useProvidersStore } from "../providers/useProvidersStore";
import { useAgentUIHighlightStore } from "../agent/uiController";
import { findParam, useNodeSpec } from "../workflow/useNodeSpecs";
import { SignedStudioImage } from "./SignedStudioMedia";
import { useStudioStore } from "./useStudioStore";

const StoryboardShotCard: React.FC<{
  projectId: string;
  shot: StudioShot;
  index: number;
  total: number;
  shotModeOptions: string[];
  durMin?: number;
  durMax?: number;
  durDefault?: number;
  busy: boolean;
  onMove: (delta: number) => void;
}> = ({
  projectId,
  shot,
  index,
  total,
  shotModeOptions,
  durMin,
  durMax,
  durDefault,
  busy,
  onMove,
}) => {
  const t = useT();
  const upsertShot = useStudioStore((s) => s.upsertShot);
  const uploadShotKeyframe = useStudioStore((s) => s.uploadShotKeyframe);
  const runStage = useStudioStore((s) => s.runStage);
  const openVersionDrawer = useStudioStore((s) => s.openVersionDrawer);
  const openGridModal = useStudioStore((s) => s.openGridModal);
  const openMaskModal = useStudioStore((s) => s.openMaskModal);
  const cardRef = useRef<HTMLDivElement | null>(null);
  const studioTargetKind = useAgentUIHighlightStore((s) => s.studioTargetKind);
  const studioTargetIds = useAgentUIHighlightStore((s) => s.studioTargetIds);
  const studioFocusSeq = useAgentUIHighlightStore((s) => s.studioFocusSeq);
  const studioClearDraftSeq = useAgentUIHighlightStore((s) => s.studioClearDraftSeq);
  const isAgentFocused = studioTargetKind === "shot" && studioTargetIds.includes(shot.id);
  const isPrimaryTarget = studioTargetKind === "shot" && studioTargetIds[0] === shot.id;

  const [draft, setDraft] = useState<{
    title?: string;
    shotMode?: StudioShotMode;
    durationSec?: number;
    seedText?: string;
    tagsText?: string;
    imagePrompt?: string;
    videoPrompt?: string;
    narrationText?: string;
    dialogues?: StudioDialogueLine[];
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

  const title = draft.title ?? shot.title;
  const shotMode = draft.shotMode ?? shot.shot_mode;
  const durationSec = draft.durationSec ?? shot.duration_sec;
  const seedText =
    draft.seedText ?? (shot.seed !== undefined && shot.seed > 0 ? String(shot.seed) : "");
  const tagsText = draft.tagsText ?? (shot.ref_asset_tags ?? []).join(", ");
  const imagePrompt = draft.imagePrompt ?? shot.image_prompt;
  const videoPrompt = draft.videoPrompt ?? shot.video_prompt;
  const narrationText = draft.narrationText ?? shot.narration_text;
  const dialogues = draft.dialogues ?? shot.dialogues ?? [];

  const parsedTags = tagsText
    .split(",")
    .map((s) => s.trim())
    .filter(Boolean);

  const trimmedSeed = seedText.trim();
  const parsedSeedNum = trimmedSeed === "" ? 0 : Number(trimmedSeed);
  const parsedSeed =
    Number.isFinite(parsedSeedNum) && parsedSeedNum > 0 ? Math.floor(parsedSeedNum) : 0;

  const hasActiveDialogues = dialogues.some((d) => d.speaker.trim() !== "" || d.line.trim() !== "");
  const hasDualSpeechConflict = narrationText.trim() !== "" && hasActiveDialogues;

  const updateDialogueAt = (rowIdx: number, patch: Partial<StudioDialogueLine>) => {
    setDraft((prev) => {
      const current = prev.dialogues ?? shot.dialogues ?? [];
      return {
        ...prev,
        dialogues: current.map((row, i) => (i === rowIdx ? { ...row, ...patch } : row)),
      };
    });
  };

  const addDialogueRow = () => {
    setDraft((prev) => {
      const current = prev.dialogues ?? shot.dialogues ?? [];
      return {
        ...prev,
        dialogues: [...current, { speaker: "", line: "", emotion: "" }],
      };
    });
  };

  const removeDialogueRow = (rowIdx: number) => {
    setDraft((prev) => {
      const current = prev.dialogues ?? shot.dialogues ?? [];
      return {
        ...prev,
        dialogues: current.filter((_, i) => i !== rowIdx),
      };
    });
  };

  return (
    <div
      ref={cardRef}
      data-agent-card-id={shot.id}
      className={`studio-item-card ${isAgentFocused ? "studio-item-card--agent-focus" : ""}`}
    >
      <div className="studio-item-head">
        <div className="studio-item-head-left">
          <Badge>#{shot.seq}</Badge>
          {shot.scene_code && <Badge>{shot.scene_code}</Badge>}
          <Badge>{t(`studio.shotStatus.${shot.status}`)}</Badge>
          {isAgentFocused && (
            <Badge className="studio-agent-review-badge">{t("studio.common.agentReviewBadge")}</Badge>
          )}
        </div>
        <div className="studio-toolbar">
          <Button
            variant="ghost"
            size="sm"
            iconOnly
            onClick={() => onMove(-1)}
            disabled={busy || index === 0}
            title={t("studio.storyboard.moveUp")}
            aria-label={t("studio.storyboard.moveUp")}
          >
            <ArrowUp size={13} />
          </Button>
          <Button
            variant="ghost"
            size="sm"
            iconOnly
            onClick={() => onMove(1)}
            disabled={busy || index === total - 1}
            title={t("studio.storyboard.moveDown")}
            aria-label={t("studio.storyboard.moveDown")}
          >
            <ArrowDown size={13} />
          </Button>
          <Button
            variant="ghost"
            size="sm"
            iconOnly
            onClick={() =>
              void upsertShot({
                id: shot.id,
                episode_id: shot.episode_id,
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
            assetId={shot.keyframe_asset_id}
            alt={shot.title}
            placeholder={t("studio.storyboard.noKeyframe")}
          />
        </div>

        <div className="studio-detail-hero__fields">
          <div className="studio-settings-pair">
            <div className="form-group">
              <label className="field-label" htmlFor={`sb-title-${shot.id}`}>
                {t("studio.storyboard.shotTitle")}
              </label>
              <input
                id={`sb-title-${shot.id}`}
                className="input-control"
                value={title}
                onChange={(e) => setDraft((prev) => ({ ...prev, title: e.target.value }))}
                placeholder={t("studio.storyboard.shotTitle")}
                aria-label={t("studio.storyboard.shotTitle")}
                disabled={busy}
              />
            </div>

            <div className="form-group">
              <label className="field-label" htmlFor={`sb-dur-${shot.id}`}>
                {t("studio.storyboard.durationSec")}
              </label>
              <input
                id={`sb-dur-${shot.id}`}
                type="number"
                min={durMin}
                max={durMax}
                className="input-control"
                value={durationSec}
                aria-label={t("studio.storyboard.durationSec")}
                onChange={(e) => {
                  const raw = Number(e.target.value);
                  const floor = durMin ?? 1;
                  const ceil = durMax;
                  const next = Number.isFinite(raw) && raw > 0 ? raw : (durDefault ?? floor);
                  const clamped =
                    ceil !== undefined
                      ? Math.min(ceil, Math.max(floor, next))
                      : Math.max(floor, next);
                  setDraft((prev) => ({ ...prev, durationSec: clamped }));
                }}
                disabled={busy}
              />
            </div>
          </div>

          <div className="studio-settings-pair">
            <div className="form-group">
              <label className="field-label" htmlFor={`sb-mode-${shot.id}`}>
                {t("studio.storyboard.shotMode")}
              </label>
              <select
                id={`sb-mode-${shot.id}`}
                className="input-control"
                value={shotMode}
                onChange={(e) =>
                  setDraft((prev) => ({ ...prev, shotMode: e.target.value as StudioShotMode }))
                }
                aria-label={t("studio.storyboard.shotMode")}
                disabled={busy}
              >
                {shotModeOptions.map((m) => {
                  const modeKey = `studio.shotMode.${m}`;
                  return (
                    <option key={m} value={m}>
                      {isMessageKey(modeKey) ? t(modeKey) : m}
                    </option>
                  );
                })}
              </select>
            </div>

            <div className="form-group">
              <label className="field-label" htmlFor={`sb-tags-${shot.id}`}>
                {t("studio.storyboard.tags")}
              </label>
              <input
                id={`sb-tags-${shot.id}`}
                className="input-control"
                value={tagsText}
                onChange={(e) => setDraft((prev) => ({ ...prev, tagsText: e.target.value }))}
                placeholder={t("studio.storyboard.tags")}
                aria-label={t("studio.storyboard.tags")}
                disabled={busy}
              />
            </div>
          </div>

          <div className="studio-settings-pair">
            <div className="form-group">
              <label className="field-label" htmlFor={`sb-narr-${shot.id}`}>
                {t("studio.storyboard.narrationText")}
              </label>
              <input
                id={`sb-narr-${shot.id}`}
                className="input-control"
                value={narrationText}
                onChange={(e) => setDraft((prev) => ({ ...prev, narrationText: e.target.value }))}
                placeholder={t("studio.storyboard.narrationText")}
                aria-label={t("studio.storyboard.narrationText")}
                disabled={busy}
              />
            </div>

            <div className="form-group">
              <label className="field-label" htmlFor={`sb-seed-${shot.id}`}>
                {t("studio.storyboard.seed")}
              </label>
              <input
                id={`sb-seed-${shot.id}`}
                type="number"
                min={0}
                step={1}
                className="input-control"
                value={seedText}
                onChange={(e) => setDraft((prev) => ({ ...prev, seedText: e.target.value }))}
                placeholder={t("studio.storyboard.seed")}
                aria-label={t("studio.storyboard.seed")}
                disabled={busy}
              />
            </div>
          </div>
        </div>
      </div>

      <div className="studio-dialogue-section">
        <div className="studio-dialogue-header">
          <span className="field-label">{t("studio.storyboard.dialoguesLabel")}</span>
          <Button variant="ghost" size="xs" onClick={addDialogueRow} disabled={busy}>
            <Plus size={12} />
            {t("studio.storyboard.addDialogue")}
          </Button>
        </div>
        {dialogues.length > 0 && (
          <div className="studio-dialogue-list">
            {dialogues.map((dlg, rowIdx) => (
              <div key={rowIdx} className="studio-dialogue-row">
                <input
                  className="input-control"
                  value={dlg.speaker}
                  onChange={(e) => updateDialogueAt(rowIdx, { speaker: e.target.value })}
                  placeholder={t("studio.storyboard.dialogueSpeaker")}
                  aria-label={`${t("studio.storyboard.dialogueSpeaker")} ${rowIdx + 1}`}
                  disabled={busy}
                />
                <input
                  className="input-control"
                  value={dlg.line}
                  onChange={(e) => updateDialogueAt(rowIdx, { line: e.target.value })}
                  placeholder={t("studio.storyboard.dialogueLine")}
                  aria-label={`${t("studio.storyboard.dialogueLine")} ${rowIdx + 1}`}
                  disabled={busy}
                />
                <input
                  className="input-control"
                  value={dlg.emotion ?? ""}
                  onChange={(e) => updateDialogueAt(rowIdx, { emotion: e.target.value })}
                  placeholder={t("studio.storyboard.dialogueEmotion")}
                  aria-label={`${t("studio.storyboard.dialogueEmotion")} ${rowIdx + 1}`}
                  disabled={busy}
                />
                <Button
                  variant="ghost"
                  size="xs"
                  iconOnly
                  onClick={() => removeDialogueRow(rowIdx)}
                  disabled={busy}
                  aria-label={t("studio.storyboard.removeDialogue")}
                  title={t("studio.storyboard.removeDialogue")}
                >
                  <Trash2 size={12} />
                </Button>
              </div>
            ))}
          </div>
        )}
        {hasDualSpeechConflict && (
          <p className="studio-notice studio-notice--error" role="alert">
            {t("studio.storyboard.dualSpeechConflict")}
          </p>
        )}
      </div>

      <div className="studio-settings-pair">
        <div className="form-group">
          <label className="field-label" htmlFor={`sb-img-${shot.id}`}>
            {t("studio.storyboard.imagePrompt")}
          </label>
          <textarea
            id={`sb-img-${shot.id}`}
            className="studio-textarea studio-textarea--compact"
            value={imagePrompt}
            onChange={(e) => setDraft((prev) => ({ ...prev, imagePrompt: e.target.value }))}
            placeholder={t("studio.storyboard.imagePrompt")}
            aria-label={t("studio.storyboard.imagePrompt")}
            disabled={busy}
          />
        </div>

        <div className="form-group">
          <label className="field-label" htmlFor={`sb-vid-${shot.id}`}>
            {t("studio.storyboard.videoPrompt")}
          </label>
          <textarea
            id={`sb-vid-${shot.id}`}
            className="studio-textarea studio-textarea--compact"
            value={videoPrompt}
            onChange={(e) => setDraft((prev) => ({ ...prev, videoPrompt: e.target.value }))}
            placeholder={t("studio.storyboard.videoPrompt")}
            aria-label={t("studio.storyboard.videoPrompt")}
            disabled={busy}
          />
        </div>
      </div>

      <div className="studio-card-footer">
        <Button
          variant="secondary"
          size="sm"
          onClick={async () => {
            const cleanedDialogues = dialogues
              .map((d) => ({
                speaker: d.speaker.trim(),
                line: d.line.trim(),
                ...(d.emotion?.trim() ? { emotion: d.emotion.trim() } : {}),
              }))
              .filter((d) => d.speaker !== "" || d.line !== "");
            const ok = await upsertShot({
              id: shot.id,
              episode_id: shot.episode_id,
              title,
              shot_mode: shotMode,
              duration_sec: durationSec,
              seed: parsedSeed,
              ref_asset_tags: parsedTags,
              image_prompt: imagePrompt,
              video_prompt: videoPrompt,
              narration_text: narrationText,
              dialogues: cleanedDialogues,
            });
            if (ok) setDraft({});
          }}
          disabled={busy || hasDualSpeechConflict}
        >
          <Save size={13} />
          {t("studio.common.save")}
        </Button>
        <Button
          variant="primary"
          size="sm"
          onClick={() => void runStage("generate_keyframes", { shot_ids: [shot.id], force: true })}
          disabled={busy}
        >
          <ImageIcon size={13} />
          {t("studio.storyboard.genKeyframe")}
        </Button>
        <ActionMenu label={t("studio.common.moreActions")} className="studio-card-footer__menu">
          <Button
            variant="ghost"
            size="sm"
            onClick={async () => {
              const f = await pickStudioFile("image");
              if (f) await uploadShotKeyframe(shot.id, f);
            }}
            disabled={busy}
          >
            <Upload size={13} />
            {t("studio.storyboard.uploadKeyframe")}
          </Button>
          <Button
            variant="ghost"
            size="sm"
            onClick={() =>
              openVersionDrawer({
                projectId,
                episodeId: shot.episode_id,
                targetKind: "keyframe",
                targetId: shot.id,
                label: shot.title,
                mediaPath: shot.keyframe_path,
                mediaAssetId: shot.keyframe_asset_id,
                promptExpected: imagePrompt,
              })
            }
            disabled={busy}
          >
            <Layers size={13} />
            {t("studio.versions.button")}
          </Button>
          {shot.keyframe_path && (
            <>
              <Button
                variant="ghost"
                size="sm"
                onClick={() =>
                  openGridModal({
                    projectId,
                    episodeId: shot.episode_id,
                    targetKind: "keyframe",
                    targetId: shot.id,
                    imagePath: shot.keyframe_path,
                    assetId: shot.keyframe_asset_id,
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
                    projectId,
                    episodeId: shot.episode_id,
                    targetKind: "keyframe",
                    targetId: shot.id,
                    imagePath: shot.keyframe_path,
                    assetId: shot.keyframe_asset_id,
                    defaultPrompt: imagePrompt,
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

export const StoryboardStagePanel: React.FC<{
  detail: StudioEpisodeDetailResult;
  textModel: string;
  imageModel: string;
}> = ({ detail, textModel, imageModel }) => {
  const t = useT();
  const shotSpec = useNodeSpec(NodeTypes.AUTHOR_SHOT_PROMPTS);
  const shotModeParam = findParam(shotSpec, "shot_mode_default");
  const shotModes = shotModeParam?.options ?? [...StudioShotModeValues];
  const defaultShotMode = (
    detail.project.production_mode === "r2v"
      ? "r2v"
      : shotModeParam?.default || shotModes[0] || "single"
  ) as StudioShotMode;
  const defaultSceneCode =
    detail.normalized_script?.scenes?.[0]?.code ??
    detail.shots[detail.shots.length - 1]?.scene_code ??
    "";
  const durParam = findParam(shotSpec, "default_duration_sec");
  const durMin = durParam?.min;
  const durMax = durParam?.max;
  const durDefault = durParam?.default ? Number(durParam.default) : undefined;
  const runStage = useStudioStore((s) => s.runStage);
  const enqueueBatch = useStudioStore((s) => s.enqueueBatch);
  const upsertShot = useStudioStore((s) => s.upsertShot);
  const reorderShots = useStudioStore((s) => s.reorderShots);
  const runningStage = useStudioStore((s) => s.runningStage);
  const saving = useStudioStore((s) => s.saving);

  const busy = saving || runningStage !== null;
  const providerDefaults = useProvidersStore((s) => s.defaults);
  const hasTextProvider = isTextProviderConfigured(providerDefaults, textModel);
  const [selectedShotId, setSelectedShotId] = useState<string | null>(null);
  const activeIndex = Math.max(
    0,
    detail.shots.findIndex((s) => s.id === selectedShotId)
  );
  const activeShot = detail.shots[activeIndex];

  const handleAuthorShots = async () => {
    if (!hasTextProvider) {
      delegateStudioStageToAgent({
        projectId: detail.project.id,
        episodeId: detail.episode.id,
        stage: "author_shots",
        prompt: t("studio.agentDelegate.authorShots", {
          episodeId: detail.episode.id,
          projectId: detail.project.id,
        }),
      });
      return;
    }
    await runStage("author_shots", textModel ? { model: textModel } : {});
  };

  const handleMove = (index: number, delta: number) => {
    const nextIdx = index + delta;
    if (nextIdx < 0 || nextIdx >= detail.shots.length) return;
    const ids = detail.shots.map((s) => s.id);
    const [moved] = ids.splice(index, 1);
    ids.splice(nextIdx, 0, moved);
    void reorderShots(ids);
  };

  return (
    <div className="studio-form-stack">
      <div className="studio-stage-header">
        <h2 className="studio-stage-title">{t("studio.storyboard.title")}</h2>
        <div className="studio-toolbar">
          <Button
            variant="secondary"
            size="sm"
            onClick={() => void handleAuthorShots()}
            disabled={
              busy ||
              (!detail.normalized_script &&
                (hasTextProvider || (detail.raw_script ?? "").trim() === ""))
            }
            title={!hasTextProvider ? t("studio.agentDelegate.tooltip") : shotSpec?.description}
          >
            {runningStage === "author_shots" ? (
              <Loader2 size={13} className="animate-spin" />
            ) : (
              <Sparkles size={13} />
            )}
            {t("studio.storyboard.author")}
          </Button>
          <Button
            variant="primary"
            size="sm"
            onClick={() =>
              void enqueueBatch({
                stage: "generate_keyframes",
                ...(imageModel ? { model: imageModel } : {}),
              })
            }
            disabled={busy || detail.shots.length === 0}
          >
            {runningStage === "generate_keyframes" ? (
              <Loader2 size={13} className="animate-spin" />
            ) : (
              <Wand2 size={13} />
            )}
            {t("studio.storyboard.generateKeyframes")}
          </Button>
          <Button
            variant="ghost"
            size="sm"
            onClick={() =>
              void upsertShot({
                episode_id: detail.episode.id,
                ...(defaultSceneCode ? { scene_code: defaultSceneCode } : {}),
                title: t("studio.storyboard.defaultShotTitle", { num: detail.shots.length + 1 }),
                shot_mode: defaultShotMode,
                ...(durDefault !== undefined ? { duration_sec: durDefault } : {}),
              })
            }
            disabled={busy}
          >
            <Plus size={13} />
            {t("studio.storyboard.addShot")}
          </Button>
        </div>
      </div>

      {detail.shots.length === 0 ? (
        <div className="studio-empty-state">
          <Clapperboard size={28} />
          <p>{t("studio.storyboard.empty")}</p>
        </div>
      ) : (
        <div className="studio-split-view">
          <div
            className="studio-split-list"
            role="listbox"
            aria-label={t("studio.storyboard.title")}
          >
            <div className="studio-ref-list__head">
              <span className="studio-sidebar-title">
                {t("studio.storyboard.listTitle", { count: detail.shots.length })}
              </span>
            </div>
            {detail.shots.map((shot, idx) => {
              const isSelected = activeShot?.id === shot.id;
              return (
                <div
                  key={shot.id}
                  className={`studio-split-item${isSelected ? " studio-split-item--active" : ""}`}
                >
                  <button
                    type="button"
                    role="option"
                    aria-selected={isSelected}
                    className="studio-split-item__main"
                    onClick={() => setSelectedShotId(shot.id)}
                  >
                    <span className="studio-split-item__title">
                      #{shot.seq} {shot.title}
                    </span>
                    <span className="studio-split-item__sub">
                      {t(`studio.shotStatus.${shot.status}`)} · {shot.duration_sec}s
                    </span>
                  </button>
                  <div className="studio-split-item__order">
                    <Button
                      variant="ghost"
                      size="xs"
                      iconOnly
                      onClick={() => handleMove(idx, -1)}
                      disabled={busy || idx === 0}
                      title={t("studio.storyboard.moveUp")}
                      aria-label={t("studio.storyboard.moveUp")}
                    >
                      <ArrowUp size={12} />
                    </Button>
                    <Button
                      variant="ghost"
                      size="xs"
                      iconOnly
                      onClick={() => handleMove(idx, 1)}
                      disabled={busy || idx === detail.shots.length - 1}
                      title={t("studio.storyboard.moveDown")}
                      aria-label={t("studio.storyboard.moveDown")}
                    >
                      <ArrowDown size={12} />
                    </Button>
                  </div>
                </div>
              );
            })}
          </div>

          {activeShot && (
            <div className="studio-split-detail">
              <StoryboardShotCard
                key={activeShot.id}
                projectId={detail.project.id}
                shot={activeShot}
                index={activeIndex}
                total={detail.shots.length}
                shotModeOptions={shotModes}
                durMin={durMin}
                durMax={durMax}
                durDefault={durDefault}
                busy={busy}
                onMove={(delta) => handleMove(activeIndex, delta)}
              />
            </div>
          )}
        </div>
      )}
    </div>
  );
};
