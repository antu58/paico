type UpdateInfo = { id: string; forced: boolean; label: string; notes: string; channel: "stable" | "beta" };

export type UpdateState = {
  beta: boolean;
  origin?: string;
  required?: boolean;
  status: "idle" | "checking" | "current" | "available" | "downloading" | "verifying" | "draining" | "installing" | "error";
  release?: UpdateInfo;
  manual?: UpdateInfo;
  partial?: boolean;
  progress?: number;
  error?: "check" | "download" | "checksum" | "identity" | "readonly" | "development" | "install";
};
