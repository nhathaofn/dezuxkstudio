import type { useEditorStore } from "../features/editor/useEditorStore";
import type { useStudioStore } from "../features/studio/useStudioStore";

// Each project view fetches its initial list on mount. After the first visit,
// keep its store subscribed even while the user is on a different route.
export const projectStores: { editor?: typeof useEditorStore; studio?: typeof useStudioStore } = {};
