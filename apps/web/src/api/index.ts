import { createPreviewApi } from "./preview";
import { createRemoteApi } from "./remote";
import { createNodeCapabilitiesApi } from "./nodeCapabilities";
import { isPreviewMode } from "./mode";
const base = import.meta.env.VITE_API_BASE?.trim();
export const api =
  isPreviewMode()
    ? createPreviewApi()
    : createRemoteApi(base || "");
export const nodeApi = createNodeCapabilitiesApi(api.mode, base || "");

export type { RecommendedSkill, SkillReference, SkiffApi } from "./models";
export type * from "./types";
export type * from "./cloudAgents";
