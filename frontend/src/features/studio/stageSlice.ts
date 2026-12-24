import { appConfig } from "../../config/appConfig";
import {
  Actions,
  NodeTypes,
  type ProbeMediaOutput,
  type StudioBatchStatus,
  type StudioProjectChangedAction,
} from "../../contracts/generated";
import { rtClient, toActionError, uploadMediaFile } from "../../lib/rtClient";
import { normalizeEpisodeDetail } from "./studioFormatters";
import { isHeavyStudioStage, type StudioGet, type StudioSet, type StudioState } from "./storeTypes";

const episodeRefreshTimers = new Map<string, ReturnType<typeof setTimeout>>();
export function cancelEpisodeRefresh() {
  for (const timer of episodeRefreshTimers.values()) clearTimeout(timer);
  episodeRefreshTimers.clear();
}

function fileToBase64(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => {
      const result = typeof reader.result === "string" ? reader.result : "";
      const comma = result.indexOf(",");
      resolve(comma >= 0 ? result.slice(comma + 1) : result);
    };
    reader.onerror = () => reject(reader.error ?? new Error("Failed to read file"));
    reader.readAsDataURL(file);
  });
}

export function createStageSlice(
  set: StudioSet,
  get: StudioGet
): Pick<
  StudioState,
  | "saveScript"
  | "importScriptFile"
  | "upsertAsset"
  | "uploadAssetImage"
  | "upsertShot"
  | "uploadShotKeyframe"
  | "reorderShots"
  | "runStage"
  | "probeShot"
  | "runShotDubMux"
  | "runShotLipSync"
  | "receiveProjectChanged"
  | "receiveEpisodeUpdated"
  | "receiveBatchProgress"
> {
  return {
    saveScript: async (rawScript) => {
      const epId = get().activeEpisodeId;
      if (!epId) return false;
      set({ saving: true, error: null });
      try {
        const detail = normalizeEpisodeDetail(
          await rtClient.request(Actions.STUDIO_EPISODE_SAVE_SCRIPT, {
            episode_id: epId,
            raw_script: rawScript,
          })
        );
        set({
          episodeDetail: detail,
          saving: false,
          lastSummary: detail.episode.raw_script_path || detail.episode.code,
        });
        return true;
      } catch (err) {
        set({ error: toActionError(err), saving: false });
        return false;
      }
    },

    importScriptFile: async (file) => {
      const epId = get().activeEpisodeId;
      if (!epId) return null;
      set({ saving: true, error: null });
      try {
        const dataBase64 = await fileToBase64(file);
        const res = await rtClient.request(Actions.STUDIO_IMPORT_SCRIPT_FILE, {
          episode_id: epId,
          file_name: file.name,
          data_base64: dataBase64,
          save_to_episode: true,
        });
        set((s) => ({
          episodeDetail: res.episode ? normalizeEpisodeDetail(res.episode) : s.episodeDetail,
          saving: false,
          lastSummary: res.file_name,
        }));
        return res.text;
      } catch (err) {
        set({ error: toActionError(err), saving: false });
        return null;
      }
    },

    upsertAsset: async (payload) => {
      set({ saving: true, error: null });
      try {
        const res = await rtClient.request(Actions.STUDIO_ASSET_UPSERT, payload);
        set((s) => ({
          episodeDetail: s.episodeDetail
            ? { ...s.episodeDetail, assets: res.assets ?? [] }
            : s.episodeDetail,
          projectDetail: s.projectDetail
            ? { ...s.projectDetail, assets: res.assets ?? [] }
            : s.projectDetail,
          saving: false,
        }));
        return true;
      } catch (err) {
        set({ error: toActionError(err), saving: false });
        return false;
      }
    },

    uploadAssetImage: async (assetId, file) => {
      const ep = get().episodeDetail;
      const asset = ep?.assets.find((a) => a.id === assetId);
      if (!ep || !asset) return false;
      set({ saving: true, error: null });
      try {
        const uploaded = await uploadMediaFile(file);
        const reg = await rtClient.request(Actions.MEDIA_REGISTER_INPUT, {
          file_path: uploaded.path,
          kind: "image",
          source_node: "studio.asset_upload",
        });
        return await get().upsertAsset({
          id: asset.id,
          project_id: asset.project_id,
          kind: asset.kind,
          name: asset.name,
          code_tag: asset.code_tag,
          description: asset.description,
          prompt: asset.prompt,
          primary_asset_id: reg.id,
          primary_path: reg.file_path,
        });
      } catch (err) {
        set({ error: toActionError(err), saving: false });
        return false;
      }
    },

    upsertShot: async (payload) => {
      set({ saving: true, error: null });
      try {
        const res = await rtClient.request(Actions.STUDIO_SHOT_UPSERT, payload);
        set((s) => ({
          episodeDetail: s.episodeDetail
            ? normalizeEpisodeDetail({ ...s.episodeDetail, shots: res.shots ?? [] })
            : s.episodeDetail,
          saving: false,
        }));
        return true;
      } catch (err) {
        set({ error: toActionError(err), saving: false });
        return false;
      }
    },

    uploadShotKeyframe: async (shotId, file) => {
      const ep = get().episodeDetail;
      const shot = ep?.shots.find((sh) => sh.id === shotId);
      if (!ep || !shot) return false;
      set({ saving: true, error: null });
      try {
        const uploaded = await uploadMediaFile(file);
        const reg = await rtClient.request(Actions.MEDIA_REGISTER_INPUT, {
          file_path: uploaded.path,
          kind: "image",
          source_node: "studio.keyframe_upload",
        });
        return await get().upsertShot({
          id: shot.id,
          episode_id: shot.episode_id,
          keyframe_asset_id: reg.id,
          keyframe_path: reg.file_path,
          status:
            shot.status === "pending" || shot.status === "failed" ? "keyframe_ready" : shot.status,
        });
      } catch (err) {
        set({ error: toActionError(err), saving: false });
        return false;
      }
    },

    reorderShots: async (shotIDs) => {
      const epId = get().activeEpisodeId;
      if (!epId) return;
      set({ saving: true, error: null });
      try {
        const res = await rtClient.request(Actions.STUDIO_SHOT_REORDER, {
          episode_id: epId,
          shot_ids: shotIDs,
        });
        set((s) => ({
          episodeDetail: s.episodeDetail
            ? normalizeEpisodeDetail({ ...s.episodeDetail, shots: res.shots ?? [] })
            : s.episodeDetail,
          saving: false,
        }));
      } catch (err) {
        set({ error: toActionError(err), saving: false });
      }
    },

    runStage: async (stage, opts = {}) => {
      const epId = get().activeEpisodeId;
      if (!epId) return false;
      const proj = get().projectDetail?.project;
      if (proj && !proj.auto_approve_batches && !opts.approved && isHeavyStudioStage(stage)) {
        const preflight = await get().runBatchPreflight(stage, opts.model, undefined);
        if (!preflight) {
          return false;
        }
        set({ pendingPreflight: { mode: "stage", stage, opts: { ...opts }, preflight } });
        return false;
      }
      set({
        runningStage: stage,
        actionProgress: null,
        batchProgress: null,
        error: null,
      });
      try {
        const res = await rtClient.request(
          Actions.STUDIO_EPISODE_RUN_STAGE,
          {
            episode_id: epId,
            stage,
            ...opts,
          },
          {
            onProgress: (p) => {
              if (!p.heartbeat && epId === get().activeEpisodeId) set({ actionProgress: p });
            },
          }
        );
        if (epId !== get().activeEpisodeId) return true;
        set({
          episodeDetail: normalizeEpisodeDetail(res.episode),
          runningStage: null,
          actionProgress: null,
          lastSummary: res.summary || stage,
        });
        return true;
      } catch (err) {
        set({
          error: toActionError(err),
          runningStage: null,
          actionProgress: null,
        });
        return false;
      }
    },

    probeShot: async (shot) => {
      if (!shot.video_path) return null;
      try {
        const res = await rtClient.request(Actions.WORKFLOW_RUN_NODE, {
          type: NodeTypes.PROBE_MEDIA,
          input: {
            media: { kind: "video", localUrl: shot.video_path },
          },
        });
        const out = res.output as ProbeMediaOutput;
        set((s) => ({
          probeMap: { ...s.probeMap, [shot.id]: out },
        }));
        return out;
      } catch (err) {
        set({ error: toActionError(err) });
        return null;
      }
    },

    receiveProjectChanged: (evt) => {
      void get().fetchProjects();
      const curPid = get().activeProjectId;
      if (evt.action === ("synced" satisfies StudioProjectChangedAction) && !evt.project_id) {
        if (curPid) {
          void get().selectProject(curPid, { preserveEpisode: true });
        }
        return;
      }
      if (
        evt.project_id &&
        evt.project_id === curPid &&
        evt.action !== ("deleted" satisfies StudioProjectChangedAction)
      ) {
        void get().selectProject(evt.project_id, { preserveEpisode: true });
      }
    },

    receiveEpisodeUpdated: (evt) => {
      const curPid = get().activeProjectId;
      if (evt.project_id && evt.project_id === curPid && evt.episode_id) {
        const known = get().projectDetail?.episodes.some((e) => e.id === evt.episode_id);
        if (!known) {
          void get().selectProject(curPid, { preserveEpisode: true });
        }
      }
      if (evt.project_id === curPid && evt.episode_id && evt.episode_id === get().activeEpisodeId) {
        if (!get().runningStage) {
          const epId = evt.episode_id;
          const prevTimer = episodeRefreshTimers.get(epId);
          if (prevTimer) clearTimeout(prevTimer);
          episodeRefreshTimers.set(
            epId,
            setTimeout(() => {
              episodeRefreshTimers.delete(epId);
              if (get().activeEpisodeId === epId && !get().runningStage) {
                void get().selectEpisode(epId, { preserveStage: true, silent: true });
              }
            }, appConfig.studio.ui.episodeRefreshDebounceMs)
          );
        }
      }
    },

    receiveBatchProgress: (evt) => {
      if (evt.episode_id === get().activeEpisodeId) {
        set({
          batchProgress: evt.status === ("running" satisfies StudioBatchStatus) ? evt : null,
        });
      }
    },

    runShotDubMux: async ({
      shot,
      videoPath,
      audioPath,
      text,
      modelRef,
      voice,
      overflowMode,
      duckOriginal,
      originalVolume,
      approved,
    }) => {
      const vid = (videoPath ?? shot.video_path).trim();
      if (!vid) return false;
      const epId = get().activeEpisodeId ?? shot.episode_id;
      const aud = (audioPath ?? shot.audio_path ?? "").trim();
      const spoken = (
        text ??
        (shot.narration_text ||
          shot.dialogues
            ?.map((d) => d.line)
            .filter(Boolean)
            .join(" ")) ??
        ""
      ).trim();
      const proj = get().projectDetail?.project;
      if (proj && !proj.auto_approve_batches && !approved) {
        const preflight = await get().runBatchPreflight("tts_dub_mux", modelRef, 1);
        if (!preflight) {
          return false;
        }
        set({
          pendingPreflight: {
            mode: "dub_mux",
            stage: "tts_dub_mux",
            opts: {
              shot,
              videoPath,
              audioPath,
              text: spoken || undefined,
              modelRef,
              voice,
              overflowMode,
              duckOriginal,
              originalVolume,
            },
            preflight,
          },
        });
        return false;
      }
      set({ saving: true, actionProgress: null, error: null });
      try {
        const res = await rtClient.request(
          Actions.STUDIO_SHOT_DUB_MUX,
          {
            episode_id: epId,
            shot_id: shot.id,
            ...(videoPath?.trim() ? { video_path: videoPath.trim() } : {}),
            ...(aud ? { audio_path: aud } : {}),
            ...(spoken ? { text: spoken } : {}),
            ...(modelRef?.trim() ? { model_ref: modelRef.trim() } : {}),
            ...(voice?.trim() ? { voice: voice.trim() } : {}),
            ...(overflowMode ? { overflow_mode: overflowMode } : {}),
            ...(duckOriginal !== undefined ? { duck_original: duckOriginal } : {}),
            ...(originalVolume !== undefined && Number.isFinite(originalVolume)
              ? { original_volume: originalVolume }
              : {}),
            approved: approved ?? true,
          },
          { onProgress: (p) => !p.heartbeat && set({ actionProgress: p }) }
        );
        set((s) => ({
          saving: false,
          actionProgress: null,
          episodeDetail: res.episode ? normalizeEpisodeDetail(res.episode) : s.episodeDetail,
          lastSummary: res.path,
        }));
        if (res.version) {
          await get().fetchVersions(res.version.target_kind, res.version.target_id);
        }
        return true;
      } catch (err) {
        set({ saving: false, actionProgress: null, error: toActionError(err) });
        return false;
      }
    },

    runShotLipSync: async ({
      shot,
      videoPath,
      audioPath,
      modelRef,
      faceIndex,
      prompt,
      approved,
    }) => {
      const vid = (videoPath ?? shot.video_path).trim();
      const aud = (audioPath ?? shot.audio_path).trim();
      if (!vid || !aud) return false;
      const epId = get().activeEpisodeId ?? shot.episode_id;
      const proj = get().projectDetail?.project;
      if (proj && !proj.auto_approve_batches && !approved) {
        const preflight = await get().runBatchPreflight("lipsync", modelRef, 1);
        if (!preflight) {
          return false;
        }
        set({
          pendingPreflight: {
            mode: "lipsync",
            stage: "lipsync",
            opts: { shot, videoPath, audioPath, modelRef, faceIndex, prompt },
            preflight,
          },
        });
        return false;
      }
      set({ saving: true, actionProgress: null, error: null });
      try {
        const res = await rtClient.request(
          Actions.STUDIO_SHOT_LIPSYNC,
          {
            episode_id: epId,
            shot_id: shot.id,
            ...(videoPath?.trim() ? { video_path: videoPath.trim() } : {}),
            ...(audioPath?.trim() ? { audio_path: audioPath.trim() } : {}),
            ...(modelRef?.trim() ? { model_ref: modelRef.trim() } : {}),
            ...(faceIndex !== undefined && Number.isFinite(faceIndex)
              ? { face_index: faceIndex }
              : {}),
            ...(prompt?.trim() ? { prompt: prompt.trim() } : {}),
            approved: approved ?? true,
          },
          { onProgress: (p) => !p.heartbeat && set({ actionProgress: p }) }
        );
        set((s) => ({
          saving: false,
          actionProgress: null,
          episodeDetail: res.episode ? normalizeEpisodeDetail(res.episode) : s.episodeDetail,
          lastSummary: res.path,
        }));
        if (res.version) {
          await get().fetchVersions(res.version.target_kind, res.version.target_id);
        }
        return true;
      } catch (err) {
        set({ saving: false, actionProgress: null, error: toActionError(err) });
        return false;
      }
    },
  };
}
