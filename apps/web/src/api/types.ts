import type { AgentCapability } from "./models";

export type ProbeNodeAgentsResult = { agent_probes: AgentCapability[] };

export type WebhookAdapter = "standard" | "github" | "gitlab" | "sentry" | "linear" | "pagerduty" | "stripe";
export type TrustMode = "require_approval" | "bot_judged" | "full_trust";
export type WebhookPermission = "analyze_only" | "auto_dispatch";
export type WebhookSessionMode = "reuse" | "new_each";

export type ConnectorDelivery = {
  id: string;
  event_key: string;
  session_id?: string | null;
  status: string;
  signature_valid: boolean;
  is_sample: boolean;
  payload_preview: string;
  error_message: string;
  created_at: string;
  completed_at?: string | null;
};

export type ConnectorKind = "feishu" | "wechat" | "webhook";
export type ConnectorEvent = "worker.completed" | "worker.failed" | "schedule.failed" | "bot.send";
export type ConnectorStatus = "connected" | "connecting" | "reconnecting" | "disconnected" | "error" | "disabled" | "configured" | "unconfigured";

type ConnectorSettings = {
  app_id?: string;
  bot_id?: string;
  allowed_senders?: string[];
  inbound_enabled?: boolean;
  outbound_enabled?: boolean;
  adapter?: WebhookAdapter;
  permission?: WebhookPermission;
  session_mode?: WebhookSessionMode;
  rate_limit_per_hour?: number;
  target_url?: string;
  http_method?: "POST" | "PUT";
  signing_header?: string;
  reply_callback?: boolean;
  events?: ConnectorEvent[];
};

export type MemberConnectorConfig = ConnectorSettings & {
  has_app_secret?: boolean;
  has_secret?: boolean;
  has_outbound_secret?: boolean;
  public_id?: string;
  inbound_url?: string;
  inbound_secret_hint?: string;
};

export type MemberConnectorStatus = {
  configured: boolean;
  enabled: boolean;
  status: ConnectorStatus;
  last_tested_at?: string | null;
  last_test_ok?: boolean | null;
  last_test_error?: string | null;
};

export type MemberConnector = MemberConnectorStatus & {
  default_topic_id?: string;
  topic_unavailable?: boolean;
  trust_mode?: TrustMode;
  bound_sender?: string;
  policy_revision?: number;
  id: string;
  bot_id: string;
  name: string;
  kind: ConnectorKind;
  config: MemberConnectorConfig;
  deliveries?: ConnectorDelivery[] | null;
};

export type MemberConnectorInput = {
  default_topic_id?: string;
  trust_mode?: TrustMode;
  binding_code?: string;
  name: string;
  kind: ConnectorKind;
  enabled: boolean;
  config: ConnectorSettings & {app_secret?: string; secret?: string; outbound_secret?: string};
};
export type MemberConnectorPatch = Partial<Omit<MemberConnectorInput, "kind">>;
export type MemberConnectorResult = MemberConnector & {inbound_secret?: string};
export type ConnectorTestResult = {ok: boolean; status: string; message: string; tested_at: string; http_status?: number};

export interface MemberConnectorApi {
  listBotConnectors(botId: string): Promise<MemberConnector[]>;
  createBotConnector(botId: string, input: MemberConnectorInput): Promise<MemberConnectorResult>;
  updateBotConnector(botId: string, id: string, patch: MemberConnectorPatch): Promise<MemberConnectorResult>;
  deleteBotConnector(botId: string, id: string): Promise<void>;
  getBotConnectorStatus(botId: string, id: string): Promise<MemberConnectorStatus>;
  testBotConnector(botId: string, id: string): Promise<ConnectorTestResult>;
  rotateBotConnectorSecret(botId: string, id: string, secret?: string): Promise<MemberConnectorResult>;
}
