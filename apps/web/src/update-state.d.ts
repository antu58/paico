export type UpdateState = {
  beta: boolean;
  origin?: string;
  required?: boolean;
  status: "idle" | "checking" | "available" | "downloading" | "verifying" | "draining" | "installing" | "error";
  release?: { id: string; label: string; notes: string; forced: boolean };
  progress?: number;
  error?: "download" | "checksum" | "identity" | "readonly" | "development" | "install";
};
