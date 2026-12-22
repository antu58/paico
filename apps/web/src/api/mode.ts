// The sample workspace is only available in an explicit preview.
export function isPreviewMode(): boolean {
  return import.meta.env.MODE === "preview" || import.meta.env.VITE_MODE === "preview";
}
