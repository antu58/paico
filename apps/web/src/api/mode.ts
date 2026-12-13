import { desktop } from "../desktop";

// Keep auth-only side effects aligned with the API selected by the app.
export function isPreviewMode(): boolean {
  return import.meta.env.MODE === "preview" || import.meta.env.VITE_MODE === "preview" ||
    (!import.meta.env.PROD && !desktop && !import.meta.env.VITE_API_BASE?.trim() && import.meta.env.VITE_MODE !== "remote");
}
