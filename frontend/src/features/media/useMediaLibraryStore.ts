import { create } from "zustand";
import type { MediaAssetItem } from "../../contracts/generated";
import { deleteMediaAsset, listMediaAssets } from "../../lib/rtClient/media";
import { toActionError, type ActionError } from "../../lib/rtClient/errors";

interface MediaLibraryState {
  drawerOpen: boolean;
  assets: MediaAssetItem[];
  total: number;
  loading: boolean;
  deletingId: string | null;
  error: ActionError | Error | null;
  kindFilter: string;
  searchQuery: string;

  openDrawer: () => void;
  closeDrawer: () => void;
  toggleDrawer: () => void;
  setKindFilter: (kind: string) => void;
  setSearchQuery: (query: string) => void;
  receiveAssetsChanged: () => void;
  fetchAssets: () => Promise<void>;
  deleteAsset: (id: string, deleteFile?: boolean) => Promise<void>;
}

let generation = 0;
let searchTimer: ReturnType<typeof setTimeout> | undefined;
function cancelPending() {
  generation++;
  clearTimeout(searchTimer);
}
export const useMediaLibraryStore = create<MediaLibraryState>((set, get) => ({
  drawerOpen: false,
  assets: [],
  total: 0,
  loading: false,
  deletingId: null,
  error: null,
  kindFilter: "",
  searchQuery: "",

  openDrawer: () => {
    set({ drawerOpen: true });
    void get().fetchAssets();
  },

  closeDrawer: () => {
    cancelPending();
    set({ drawerOpen: false, loading: false });
  },

  toggleDrawer: () => {
    const next = !get().drawerOpen;
    if (!next) {
      get().closeDrawer();
      return;
    }
    set({ drawerOpen: next });
    if (next) {
      void get().fetchAssets();
    }
  },

  setKindFilter: (kindFilter) => {
    set({ kindFilter });
    void get().fetchAssets();
  },

  setSearchQuery: (searchQuery) => {
    cancelPending();
    set({ searchQuery });
    searchTimer = setTimeout(() => void get().fetchAssets(), 200);
  },

  receiveAssetsChanged: () => {
    if (get().drawerOpen || get().assets.length > 0) {
      void get().fetchAssets();
    }
  },

  fetchAssets: async () => {
    cancelPending();
    const request = generation;
    set({ loading: true, error: null });
    try {
      const { kindFilter, searchQuery } = get();
      const res = await listMediaAssets({
        kind: kindFilter || undefined,
        search: searchQuery.trim() || undefined,
      });
      if (request !== generation) return;
      set({ assets: res.assets || [], total: res.total || 0, loading: false });
    } catch (err) {
      if (request === generation) set({ error: toActionError(err), loading: false });
    }
  },

  deleteAsset: async (id: string, deleteFile = false) => {
    set({ deletingId: id });
    try {
      await deleteMediaAsset({ id, delete_file: deleteFile });
      // Optimistically remove from local assets
      set((s) => ({
        assets: s.assets.filter((a) => a.id !== id),
        total: Math.max(0, s.total - 1),
        deletingId: null,
      }));
    } catch (err) {
      set({ error: toActionError(err), deletingId: null });
      throw err;
    }
  },
}));
