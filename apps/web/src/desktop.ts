import type { AuthSession } from "./api/auth";
import type { Transfer } from "./api/nodeCapabilities";
import type { AgentKind, AgentCapability, LocalFileRef } from "./api/models";
export type RunnerState = {
  running: boolean;
  configured: boolean;
  message?: string;
  node_id?: string;
  name?: string;
  os_version?: string;
  supports_file_transfer?: boolean;
  supports_terminal?: boolean;
  supports_remote_desktop?: boolean;
  agents?: { kind: AgentKind; enabled: boolean }[];
};
export type ServerSettings = {baseUrl: string; clientId: string; proxyMode: "system" | "direct" | "custom"; proxyUrl: string};
export type FolderPermissionStatus = "unchecked" | "granted" | "denied" | "missing" | "error";
export type FolderPermission = {
  id: string;
  kind: "desktop" | "documents" | "downloads" | "volume";
  name: string;
  status: FolderPermissionStatus;
};
export type FolderPermissionsResult = { supported: boolean; entries: FolderPermission[] };
export type SystemPrivacyTarget = "files_and_folders" | "full_disk_access";
export type PowerSaveState = { preventSleep: boolean };
export type SkillCacheStats = { bytes: number; versions: number; protectedVersions: number; skippedVersions: number; skippedNodes: number };
export type SkillCacheResult = SkillCacheStats & { releasedBytes: number; clearedVersions: number };
export type AgentProbe = AgentCapability & {engine:Exclude<AgentKind,"builtin_pi"|"custom">;label?:string;alreadyAdded?:boolean};
export type DesktopAuthState = {
  status: "signed_out" | "restoring" | "authenticated";
  session: AuthSession | null;
  email?: string;
  name?: string;
  error?: string;
  gateway?: string;
  clientId?: string;
  loginId?: string;
};
// Public release platform check response, plus the native selected installer.
export type ReleaseArtifact = {
  id: string; filename: string; kind: string; arch: string; size_bytes: number;
  sha256: string; sha512: string; download_url: string;
};
export type DesktopUpdateCheck = {
  current_version: string; has_update: boolean; force_update: boolean;
  latest: { release_id: string; version: string; build_number: number; channel: string;
    platform: string; arch: string; release_notes: string; published_at: string;
    external_url?: string; artifacts: ReleaseArtifact[] } | null;
  artifact: ReleaseArtifact | null;
};
export type UpdateProgress = { received: number; total: number; percent: number; verifying: boolean };
export type PickedChatImage = {name: string; mime_type: string; bytes: Uint8Array<ArrayBuffer>};
export type ChatFileSelection<Image> = {local_files: LocalFileRef[]; images: Image[]; skipped: boolean; image_limit: boolean};
export interface DesktopBridge {
  pickChatFiles?(): Promise<ChatFileSelection<PickedChatImage>>;
  inspectLocalPaths?(files: File[]): Promise<ChatFileSelection<number>>;
  revealLocalFile?(path: string, nodeId: string): Promise<void>;
  readonly appVersion?: string;
  checkForUpdates?(): Promise<DesktopUpdateCheck>;
  downloadUpdate?(artifact: ReleaseArtifact): Promise<{filePath: string}>;
  cancelUpdateDownload?(): Promise<void>;
  openDownloadedUpdate?(filePath: string): Promise<void>;
  openExternalReleaseUrl?(url: string): Promise<void>;
  onUpdateProgress?(listener: (progress: UpdateProgress) => void): () => void;
  onUpdateCheckRequested?(listener: () => void): () => void;
  readonly windowChrome?: { platform: string; immersive: boolean; titleBarHeight: number; controlsSide: "left" | "right" | "none"; customWindowControls?: boolean; insetLeft: number; insetRight: number };
  minimizeWindow?(): Promise<void>;
  toggleMaximizeWindow?(): Promise<boolean>;
  closeWindow?(): Promise<void>;
  isWindowMaximized?(): Promise<boolean>;
  onWindowMaximizedChanged?(listener: (maximized: boolean) => void): () => void;
  setTitleBarTheme?(theme: "light" | "dark"): Promise<void>;
  setThemePreference?(theme: "system" | "light" | "dark"): Promise<void>;
  authSession?():Promise<AuthSession|null>;
  authState?():Promise<DesktopAuthState>;
  retryAuthRestore?():Promise<DesktopAuthState>;
  onAuthState?(listener:(value:DesktopAuthState)=>void):()=>void;
  storeAuthSession?(session:AuthSession):Promise<AuthSession|null>;
  accountAuthToken?(rejectedToken?:string):Promise<{token:string;expiresAt:number}|null>;
  refreshAuthSession?(token?:string):Promise<AuthSession|null>;
  clearAuthSession?():Promise<void>;
  onAuthSession?(listener:(value:AuthSession|null)=>void):()=>void;
  onWindowHidden?(listener:()=>void):()=>void;
  notifyPush?(payload:{title:string;body:string;deepLink:string}):Promise<void>;
  clearPushNotices?():Promise<void>;
  onPushNavigate?(listener:(deepLink:string)=>void):()=>void;
  notifyTransfer?(message:string):Promise<void>;
  receiveDir?():Promise<string>;
  selectReceiveDir?():Promise<string>;
  resetReceiveDir?():Promise<string>;
  revealReceivedFile?(path:string):Promise<void>;
  probeLocalAgents?(options?:{localOnly?:boolean}):Promise<AgentProbe[]>;
  onTransferResult?(listener:(event:{message:string;record?:Transfer})=>void):()=>void;
  serverSettings(): Promise<ServerSettings>;
  folderPermissionsList?(): Promise<FolderPermissionsResult>;
  folderPermissionCheck?(id: string): Promise<FolderPermissionsResult>;
  folderPermissionsAuthorizeAll?(): Promise<FolderPermissionsResult>;
  openSystemPrivacySettings?(target: SystemPrivacyTarget): Promise<void>;
  powerSettings?(): Promise<PowerSaveState>;
  setPreventSleep?(value: boolean): Promise<PowerSaveState>;
  onPowerSettingsChanged?(listener: (state: PowerSaveState) => void): () => void;
  authorize(url: string): Promise<void>;
  isDesktop: true;
  hostname: string;
  readAvatarCache(filename: string): Promise<Uint8Array | null>;
  writeAvatarCache(filename: string, bytes: Uint8Array): Promise<boolean>;
  readUserAvatarCache?(userId: string, sha256: string): Promise<Uint8Array | null>;
  writeUserAvatarCache?(userId: string, sha256: string, bytes: Uint8Array): Promise<boolean>;
  clearUserAvatarCache?(userId?: string, keepSha256?: string | null): Promise<boolean>;
  runnerStatus(): Promise<RunnerState>;
  skillCacheStats?(): Promise<SkillCacheStats>;
  clearSkillCache?(): Promise<SkillCacheResult>;
  configureRunner(config: {
    server: string;
    user_id: string;
    token: string;
    agents: { kind: AgentKind; enabled: boolean }[];
  }): Promise<RunnerState>;
  startRunner(): Promise<RunnerState>;
  stopRunner(): Promise<RunnerState>;
}
declare global {
  interface Window {
    skiffDesktop?: DesktopBridge;
  }
}
export const desktop = globalThis.window?.skiffDesktop;
