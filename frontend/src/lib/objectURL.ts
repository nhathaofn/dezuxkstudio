export function safeRevokeObjectURL(url: string | null | undefined): void {
  if (!url || typeof URL === "undefined" || typeof URL.revokeObjectURL !== "function") return;
  try {
    URL.revokeObjectURL(url);
  } catch (_err) {
    void _err;
  }
}
