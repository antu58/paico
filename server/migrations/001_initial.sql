
-- Skiff v0.1: complete baseline for a fresh database.
-- All objects are created in the connection's current schema.

-- Accounts, devices and managed execution engines

CREATE TABLE users (
    id text NOT NULL,
    subject text NOT NULL,
    created_at timestamptz DEFAULT now() NOT NULL,
    cloud_storage_quota_bytes bigint,
    memory_upkeep_enabled boolean NOT NULL DEFAULT true,
    cloud_preferences jsonb NOT NULL DEFAULT '{}',
    cloud_storage_updated_at timestamptz DEFAULT now() NOT NULL,
    default_upload_node_id text DEFAULT 'cloud'::text NOT NULL,
    deleted_at timestamptz,
    CONSTRAINT users_pkey PRIMARY KEY (id),
    CONSTRAINT users_subject_key UNIQUE (subject)
);

CREATE TABLE cloud_inventory (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    revision uuid NOT NULL DEFAULT gen_random_uuid()
);
INSERT INTO cloud_inventory DEFAULT VALUES;

CREATE FUNCTION bump_cloud_inventory() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE cloud_inventory SET revision=gen_random_uuid();
    RETURN NULL;
END;
$$;
CREATE TRIGGER users_inventory AFTER INSERT OR DELETE OR UPDATE OF id,deleted_at ON users
    FOR EACH ROW EXECUTE FUNCTION bump_cloud_inventory();

CREATE TABLE task_create_receipts (
    user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    request_id text NOT NULL,
    request_hash text NOT NULL,
    task_id text NOT NULL,
    PRIMARY KEY (user_id,request_id)
);

CREATE TABLE agent_nodes (
    user_id text NOT NULL,
    id text NOT NULL,
    owner_subject text NOT NULL,
    name text NOT NULL,
    last_seen timestamptz DEFAULT now() NOT NULL,
    online boolean DEFAULT false NOT NULL,
    connection_id text DEFAULT ''::text NOT NULL,
    device_type text DEFAULT 'server'::text NOT NULL,
    kind text GENERATED ALWAYS AS (CASE WHEN device_type = 'cloud' THEN 'cloud' ELSE 'device' END) STORED,
    supports_agents boolean DEFAULT true NOT NULL,
    supports_file_transfer boolean DEFAULT false NOT NULL,
    supports_terminal boolean DEFAULT false NOT NULL,
    supports_remote_desktop boolean DEFAULT false NOT NULL,
    mcp_capabilities jsonb DEFAULT '[]'::jsonb NOT NULL,
    created_at timestamptz DEFAULT clock_timestamp() NOT NULL,
    connection_expires_at timestamptz,
    metrics jsonb,
    default_worker_engine text,
    detected_engines text[] DEFAULT '{}'::text[] NOT NULL,
    agent_probes jsonb DEFAULT '[]'::jsonb NOT NULL,
    allowed_repos text[] DEFAULT '{}'::text[] NOT NULL,
    os_version text DEFAULT ''::text NOT NULL,
    alias text DEFAULT ''::text NOT NULL,
    joined_notified_at timestamptz,
    CONSTRAINT agent_nodes_default_worker_engine_check CHECK (default_worker_engine IN ('codex','claude','custom','agy','zcode','gemini','copilot','cursor','kimi')),
    CONSTRAINT agent_nodes_device_type_check CHECK ((device_type = ANY (ARRAY['cloud'::text, 'desktop'::text, 'server'::text, 'ios'::text, 'android'::text]))),
    CONSTRAINT agent_nodes_mcp_capabilities_check CHECK ((jsonb_typeof(mcp_capabilities) = 'array'::text)),
    CONSTRAINT agent_nodes_metrics_check CHECK (((metrics IS NULL) OR (jsonb_typeof(metrics) = 'object'::text))),
    CONSTRAINT agent_nodes_pkey PRIMARY KEY (user_id, id)
);

CREATE TABLE node_agents (
    user_id text NOT NULL,
    node_id text NOT NULL,
    id text NOT NULL,
    engine text NOT NULL,
    name text NOT NULL,
    command text DEFAULT ''::text NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    auth_status text DEFAULT 'not_required'::text NOT NULL,
    ready boolean DEFAULT false NOT NULL,
    quota jsonb,
    model text DEFAULT ''::text NOT NULL,
    thinking text DEFAULT ''::text NOT NULL,
    CONSTRAINT node_agents_auth_status_check CHECK ((auth_status = ANY (ARRAY['not_required'::text, 'unauthenticated'::text, 'authenticated'::text]))),
    CONSTRAINT node_agents_engine_check CHECK (engine IN ('codex','claude','custom','agy','zcode','gemini','copilot','cursor','kimi')),
    CONSTRAINT node_agents_model_check CHECK ((length(model) <= 512)),
    CONSTRAINT node_agents_quota_check CHECK (((quota IS NULL) OR (jsonb_typeof(quota) = 'object'::text))),
    CONSTRAINT node_agents_thinking_check CHECK ((thinking = ANY (ARRAY[''::text, 'off'::text, 'minimal'::text, 'low'::text, 'medium'::text, 'high'::text, 'xhigh'::text, 'max'::text]))),
    CONSTRAINT node_agents_pkey PRIMARY KEY (user_id, node_id, id),
    CONSTRAINT node_agents_user_id_node_id_engine_key UNIQUE (user_id, node_id, engine)
);

CREATE TABLE deleted_node_sessions (
    user_id text NOT NULL,
    node_id text NOT NULL,
    expires_at timestamptz NOT NULL,
    CONSTRAINT deleted_node_sessions_pkey PRIMARY KEY (user_id, node_id)
);

CREATE TABLE device_session_audit (
    id text NOT NULL,
    user_id text NOT NULL,
    owner_subject text NOT NULL,
    node_id text NOT NULL,
    kind text NOT NULL,
    opened_at timestamptz DEFAULT now() NOT NULL,
    closed_at timestamptz,
    CONSTRAINT device_session_audit_kind_check CHECK ((kind = ANY (ARRAY['terminal'::text, 'desktop'::text]))),
    CONSTRAINT device_session_audit_pkey PRIMARY KEY (id)
);

CREATE TABLE platform_cloud_agents (
    engine text NOT NULL,
    enabled boolean DEFAULT false NOT NULL,
    updated_at timestamptz DEFAULT clock_timestamp() NOT NULL,
    CONSTRAINT platform_cloud_agents_engine_check CHECK (engine IN ('codex','claude','agy','zcode','gemini','copilot','cursor','kimi')),
    CONSTRAINT platform_cloud_agents_pkey PRIMARY KEY (engine)
);

-- Projects, independent members and relationships

CREATE TABLE project_code_counters (
    user_id text NOT NULL,
    prefix text NOT NULL,
    last_number bigint NOT NULL,
    CONSTRAINT project_code_counters_last_number_check CHECK ((last_number > 0)),
    CONSTRAINT project_code_counters_prefix_check CHECK (prefix IN ('P','PG')),
    CONSTRAINT project_code_counters_pkey PRIMARY KEY (user_id, prefix)
);

CREATE TABLE project_groups (
    user_id text NOT NULL,
    id text NOT NULL,
    name text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    manager_bot_id text,
    created_at timestamptz DEFAULT now() NOT NULL,
    updated_at timestamptz DEFAULT now() NOT NULL,
    code text NOT NULL,
    context_note text DEFAULT ''::text NOT NULL,
    CONSTRAINT project_groups_pkey PRIMARY KEY (user_id, id),
    CONSTRAINT project_groups_user_id_code_key UNIQUE (user_id, code)
);

CREATE TABLE projects (
    user_id text NOT NULL,
    id text NOT NULL,
    group_id text,
    name text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    created_at timestamptz DEFAULT clock_timestamp() NOT NULL,
    code text NOT NULL,
    context_note text DEFAULT ''::text NOT NULL,
    CONSTRAINT projects_pkey PRIMARY KEY (user_id, id),
    CONSTRAINT projects_user_id_code_key UNIQUE (user_id, code)
);

CREATE TABLE bots (
    chat_engine text NOT NULL DEFAULT '' CHECK (chat_engine IN ('','codex','claude','agy','zcode','gemini','copilot','cursor','kimi')),
    chat_model text NOT NULL DEFAULT '',
    chat_thinking text NOT NULL DEFAULT '',
    user_id text NOT NULL,
    id text NOT NULL,
    project_id text,
    group_id text,
    kind text DEFAULT 'project'::text NOT NULL,
    role_kind text DEFAULT 'member'::text NOT NULL,
    role_type text DEFAULT 'general'::text NOT NULL,
    name text NOT NULL,
    persona text DEFAULT ''::text NOT NULL,
    avatar text DEFAULT 'mascot:A1'::text NOT NULL,
    avatar_file_id text NOT NULL,
    avatar_filename text NOT NULL,
    model text DEFAULT ''::text NOT NULL,
    thinking text DEFAULT ''::text NOT NULL,
    worker_model text DEFAULT ''::text NOT NULL,
    worker_thinking text DEFAULT ''::text NOT NULL,
    default_node_id text,
    default_engine text DEFAULT ''::text NOT NULL,
    last_node_id text,
    deleted_at timestamptz,
    last_engine text,
    summary text DEFAULT ''::text NOT NULL,
    is_protected boolean GENERATED ALWAYS AS ((kind = 'secretary'::text)) STORED,
    deleting_at timestamptz,
    last_memory_upkeep_at timestamptz,
    last_memory_upkeep_message_at timestamptz,
    profile_seq bigint NOT NULL DEFAULT 0 CHECK (profile_seq>=0),
    CONSTRAINT independent_bot CHECK (((project_id IS NULL) AND (group_id IS NULL) AND (kind = ANY (ARRAY['secretary'::text, 'project'::text])) AND (role_kind = 'member'::text))),
    CONSTRAINT bots_pkey PRIMARY KEY (user_id, id)
);

CREATE TABLE project_bots (
    user_id text NOT NULL,
    project_id text NOT NULL,
    bot_id text NOT NULL,
    created_at timestamptz DEFAULT now() NOT NULL,
    relation_description text DEFAULT ''::text NOT NULL,
    updated_at timestamptz DEFAULT now() NOT NULL,
    CONSTRAINT project_bots_pkey PRIMARY KEY (user_id, project_id, bot_id)
);

CREATE TABLE project_group_bots (
    user_id text NOT NULL,
    group_id text NOT NULL,
    bot_id text NOT NULL,
    created_at timestamptz DEFAULT now() NOT NULL,
    relation_description text DEFAULT ''::text NOT NULL,
    updated_at timestamptz DEFAULT now() NOT NULL,
    CONSTRAINT project_group_bots_pkey PRIMARY KEY (user_id, group_id, bot_id)
);

CREATE TABLE project_nodes (
    user_id text NOT NULL,
    project_id text NOT NULL,
    node_id text NOT NULL,
    relation_description text NOT NULL DEFAULT ''::text,
    CONSTRAINT project_nodes_relation_description_check
    CHECK (char_length(relation_description)<=200 AND relation_description !~ '[[:cntrl:]]'
        AND relation_description !~ '[  ]'
        AND relation_description !~* '(password|passwd|api[ _-]?key|access[ _-]?token|refresh[ _-]?token|client[ _-]?secret|authorization|cookie|token|secret|密码|密钥|令牌)[[:space:]]*[:=：][[:space:]]*[^[:space:]]+'
        AND relation_description !~* '(sk-[a-z0-9_-]+|github_pat_[a-z0-9_]+|gh[pousr]_[a-z0-9_]+|eyJ[a-z0-9_.-]{8,}|(bearer|basic)[[:space:]]+[a-z0-9+/=.~-]+|-----BEGIN [^-]*PRIVATE KEY|[a-z][a-z0-9+.-]*://[^/[:space:]]+@|[?&](key|token|secret|signature)=)'),
    CONSTRAINT project_nodes_pkey PRIMARY KEY (user_id, project_id, node_id)
);

-- Skills, immutable versions and recommended catalogue

CREATE TABLE recommended_skills (
    id text NOT NULL,
    slug text NOT NULL,
    name text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    scope text DEFAULT 'both'::text NOT NULL,
    tags text[] DEFAULT '{}'::text[] NOT NULL,
    recommended_roles text[] DEFAULT '{}'::text[] NOT NULL,
    content text NOT NULL,
    content_hash text NOT NULL,
    references_manifest jsonb DEFAULT '[]'::jsonb NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    sort_order integer DEFAULT 100 NOT NULL,
    source_type text DEFAULT 'builtin_seed'::text NOT NULL,
    source_ref text DEFAULT ''::text NOT NULL,
    created_at timestamptz DEFAULT now() NOT NULL,
    updated_at timestamptz DEFAULT now() NOT NULL,
    CONSTRAINT recommended_skills_scope_check CHECK ((scope = ANY (ARRAY['bot'::text, 'worker'::text, 'both'::text]))),
    CONSTRAINT recommended_skills_pkey PRIMARY KEY (id),
    CONSTRAINT recommended_skills_slug_key UNIQUE (slug)
);

CREATE TABLE recommended_skill_seeds (
    slug text NOT NULL,
    seeded_at timestamptz DEFAULT now() NOT NULL,
    CONSTRAINT recommended_skill_seeds_pkey PRIMARY KEY (slug)
);

CREATE TABLE skills (
    user_id text NOT NULL,
    id text NOT NULL,
    name text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    scope text DEFAULT 'both'::text NOT NULL,
    builtin boolean DEFAULT false NOT NULL,
    recommended_roles text[] DEFAULT '{}'::text[] NOT NULL,
    tags text[] DEFAULT '{}'::text[] NOT NULL,
    deleted_at timestamptz,
    retired_at timestamptz,
    recommended_skill_id text,
    builtin_mountable boolean NOT NULL DEFAULT false,
    CONSTRAINT skills_scope_check CHECK ((scope = ANY (ARRAY['bot'::text, 'worker'::text, 'both'::text]))),
    CONSTRAINT skills_pkey PRIMARY KEY (id),
    CONSTRAINT skills_user_id_id_key UNIQUE (user_id, id)
);

CREATE TABLE skill_versions (
    user_id text NOT NULL,
    skill_id text NOT NULL,
    version integer NOT NULL,
    content_hash text NOT NULL,
    source_type text NOT NULL,
    source_ref text DEFAULT ''::text NOT NULL,
    content text NOT NULL,
    created_at timestamptz DEFAULT now() NOT NULL,
    references_manifest jsonb DEFAULT '[]'::jsonb NOT NULL,
    CONSTRAINT skill_versions_content_hash_check CHECK ((content_hash ~ '^[0-9a-f]{64}$'::text)),
    CONSTRAINT skill_versions_source_type_check CHECK ((source_type = ANY (ARRAY['manual'::text, 'external'::text, 'recommended'::text]))),
    CONSTRAINT skill_versions_version_check CHECK ((version > 0)),
    CONSTRAINT skill_versions_pkey PRIMARY KEY (user_id, skill_id, version)
);

CREATE TABLE bot_skills (
    user_id text NOT NULL,
    bot_id text NOT NULL,
    skill_id text NOT NULL,
    CONSTRAINT bot_skills_pkey PRIMARY KEY (user_id, bot_id, skill_id)
);

-- Conversations, messages and attachments

CREATE TABLE bot_sessions (
    id text NOT NULL,
    user_id text NOT NULL,
    bot_id text NOT NULL,
    title text DEFAULT '新会话'::text NOT NULL,
    status text DEFAULT 'idle'::text NOT NULL,
    unread_count integer DEFAULT 0 NOT NULL,
    has_unread boolean DEFAULT false NOT NULL,
    needs_you boolean DEFAULT false NOT NULL,
    last_read_at timestamptz,
    last_message_at timestamptz DEFAULT now() NOT NULL,
    last_message_preview text DEFAULT ''::text NOT NULL,
    created_at timestamptz DEFAULT now() NOT NULL,
    updated_at timestamptz DEFAULT now() NOT NULL,
    active_turn_id text,

    deleting_at timestamptz,
    chat_engine text,
    chat_model text NOT NULL DEFAULT '',
    chat_thinking text NOT NULL DEFAULT '',
    external_session_id text DEFAULT ''::text NOT NULL,
    source_bot_id text,
    collaboration_id text,
    connector_id text,
    connector_kind text CHECK (connector_kind IN ('feishu','wechat','webhook')),
    external_chat_id text,
    closed_at timestamptz,
    engine_generation integer NOT NULL DEFAULT 0 CHECK (engine_generation >= 0),
    engine_handoff jsonb,
    active_turn_engine text,
    active_turn_generation integer,
    memory_seen_seq bigint, -- NULL: never delivered; zero is a valid acknowledged version.
    profile_seen_seq bigint NOT NULL DEFAULT 0 CHECK (profile_seen_seq>=0),
    close_after_turn_id text,
    title_customized boolean NOT NULL DEFAULT false,
    active_turn_expires_at timestamptz,
    external_session_audience text NOT NULL DEFAULT '',
    activated_at timestamptz DEFAULT now(),
    attachment_only boolean NOT NULL DEFAULT false,
    CONSTRAINT bot_sessions_chat_engine_check CHECK (chat_engine IN ('','codex','claude','agy','zcode','gemini','copilot','cursor','kimi')),
    CONSTRAINT bot_sessions_check CHECK ((has_unread = (unread_count > 0))),
    CONSTRAINT bot_sessions_status_check CHECK ((status = ANY (ARRAY['idle'::text, 'running'::text]))),
    CONSTRAINT bot_sessions_unread_count_check CHECK ((unread_count >= 0)),
    CONSTRAINT bot_sessions_pkey PRIMARY KEY (id)
);

CREATE TABLE session_messages (
    id text NOT NULL,
    session_id text NOT NULL,
    role text NOT NULL,
    content text NOT NULL,
    thinking text DEFAULT ''::text NOT NULL,
    question_card jsonb,
    execution_route jsonb,
    created_project_id text,
    created_group_id text,
    created_at timestamptz DEFAULT now() NOT NULL,
    item_id text,
    worker_ids jsonb DEFAULT '[]'::jsonb NOT NULL,
    workers jsonb DEFAULT '[]'::jsonb NOT NULL,
    card_status text,
    status text DEFAULT 'sent'::text NOT NULL,
    error text DEFAULT ''::text NOT NULL,
    turn_id text,
    attachment_count integer DEFAULT 0 NOT NULL,
    reply_to_message_id text,
    webhook_origin boolean DEFAULT false NOT NULL,
    interrupted boolean DEFAULT false NOT NULL,
    queue_input jsonb DEFAULT '{}'::jsonb NOT NULL,
    engine_switch jsonb,
    history_audience text NOT NULL DEFAULT '',
    decision_payload jsonb,
    CONSTRAINT session_messages_attachment_count_check CHECK (((attachment_count >= 0) AND (attachment_count <= 5))),
    CONSTRAINT session_messages_interrupted_role_check CHECK ((NOT interrupted OR role = 'assistant')),
    CONSTRAINT session_messages_queue_check CHECK ((status <> 'queued' OR (role = 'user' AND turn_id IS NULL))),
    CONSTRAINT session_messages_role_check CHECK (role IN ('user','assistant','system')),
    CONSTRAINT session_messages_engine_switch_check CHECK (
        (role = 'system' AND engine_switch IS NOT NULL AND status = 'sent' AND NOT interrupted AND turn_id IS NULL AND reply_to_message_id IS NULL)
        OR (role <> 'system' AND engine_switch IS NULL)),
    CONSTRAINT session_messages_status_check CHECK ((status = ANY (ARRAY['sending'::text, 'failed'::text, 'sent'::text, 'queued'::text]))),
    CONSTRAINT session_messages_pkey PRIMARY KEY (id)
);

CREATE UNIQUE INDEX collaboration_session_scope ON bot_sessions(user_id, bot_id, id);
CREATE UNIQUE INDEX collaboration_message_scope ON session_messages(session_id, id);

-- One durable handoff. Protocol-specific state flows INTO cards only.
CREATE TABLE task_cards (
    user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    id text NOT NULL,
    created_seq bigint GENERATED ALWAYS AS IDENTITY,
    task_id text,
    task_epoch bigint,
    kind text NOT NULL DEFAULT 'request' CHECK (kind IN ('request','receipt','decision')),
    purpose text NOT NULL DEFAULT 'delegate',
    from_kind text NOT NULL DEFAULT 'pai' CHECK (from_kind IN ('pai','device','owner','schedule','admission')),
    from_bot_id text,
    origin_session_id text,
    origin_message_id text UNIQUE,
    to_kind text NOT NULL DEFAULT 'pai' CHECK (to_kind IN ('pai','owner','device')),
    to_bot_id text,
    target_session_id text,
    target_task_id text,
    target_worker_id text,
    node_id text,
    project_id text,
    depends_on_id text,
    root_id text NOT NULL,
    parent_id text,
    reply_to_card_id text,
    depth integer NOT NULL DEFAULT 1 CHECK (depth BETWEEN 1 AND 3),
    origin text NOT NULL DEFAULT 'owner_workbench' CHECK (origin IN ('owner_workbench','external_im','external_webhook','schedule','memory_upkeep','business_event')),
    grant_ref text,
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','running','done','failed','canceled')),
    title text NOT NULL DEFAULT '',
    description text NOT NULL,
    progress_note text NOT NULL DEFAULT '' CHECK (char_length(progress_note)<=240),
    result_summary text NOT NULL DEFAULT '',
    error_message text NOT NULL DEFAULT '',
    attachments jsonb NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(attachments)='array'),
    secret_refs jsonb NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(secret_refs)='array' AND (to_kind='device' OR secret_refs='[]')),
    need_callback boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    started_at timestamptz,
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    completed_at timestamptz,
    turn_id text,
    lease_until timestamptz,
    available_at timestamptz NOT NULL DEFAULT now(),
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts>=0),
    effect_attempted boolean NOT NULL DEFAULT false,
    idempotency_key text,
    schedule_id text,
    rule_revision bigint,
    scheduled_for_utc timestamptz,
    PRIMARY KEY(user_id,id),
    UNIQUE(user_id,idempotency_key),
    CHECK (kind <> 'receipt' OR (reply_to_card_id IS NOT NULL AND NOT need_callback)),
    CHECK ((kind='receipt')=(reply_to_card_id IS NOT NULL)),
    CHECK (kind<>'decision' OR to_kind='owner'),
    CHECK (to_kind<>'pai' OR (to_bot_id IS NOT NULL AND target_session_id IS NOT NULL)),
    CHECK (NOT need_callback OR (from_kind='pai' AND from_bot_id IS NOT NULL AND origin_session_id IS NOT NULL)),
    CHECK (from_bot_id IS DISTINCT FROM to_bot_id OR from_bot_id IS NULL),
    CHECK (depends_on_id IS DISTINCT FROM id AND parent_id IS DISTINCT FROM id),
    FOREIGN KEY (user_id,from_bot_id,origin_session_id) REFERENCES bot_sessions(user_id,bot_id,id) ON DELETE CASCADE,
    FOREIGN KEY (user_id,to_bot_id,target_session_id) REFERENCES bot_sessions(user_id,bot_id,id) ON DELETE CASCADE,
    FOREIGN KEY (user_id,project_id) REFERENCES projects(user_id,id) ON DELETE SET NULL (project_id),
    FOREIGN KEY (user_id,depends_on_id) REFERENCES task_cards(user_id,id) ON DELETE SET NULL (depends_on_id),
    FOREIGN KEY (user_id,parent_id) REFERENCES task_cards(user_id,id) ON DELETE CASCADE,
    FOREIGN KEY (user_id,root_id) REFERENCES task_cards(user_id,id) ON DELETE CASCADE,
    FOREIGN KEY (user_id,reply_to_card_id) REFERENCES task_cards(user_id,id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX card_response ON task_cards(user_id,reply_to_card_id) WHERE reply_to_card_id IS NOT NULL;
CREATE UNIQUE INDEX card_occurrence ON task_cards(user_id,schedule_id,rule_revision,scheduled_for_utc) WHERE scheduled_for_utc IS NOT NULL;
CREATE UNIQUE INDEX card_turn ON task_cards(user_id,target_session_id,turn_id) WHERE turn_id IS NOT NULL;
CREATE INDEX card_queue ON task_cards(available_at,created_seq) WHERE status='pending' AND to_kind='pai';
CREATE INDEX card_session ON task_cards(user_id,target_session_id,status);
CREATE INDEX card_origin ON task_cards(user_id,origin_session_id,status);
CREATE INDEX card_branch ON task_cards(user_id,parent_id,status);
CREATE INDEX card_budget ON task_cards(user_id,root_id);
CREATE INDEX card_timeline ON task_cards(user_id,task_id,created_seq DESC);

ALTER TABLE bot_sessions ADD CONSTRAINT session_collaboration_source FOREIGN KEY (user_id,source_bot_id)
    REFERENCES bots(user_id,id) ON DELETE SET NULL (source_bot_id);
ALTER TABLE bot_sessions ADD CONSTRAINT session_collaboration FOREIGN KEY (user_id,collaboration_id)
    REFERENCES task_cards(user_id,id) ON DELETE SET NULL (collaboration_id) DEFERRABLE INITIALLY DEFERRED;

CREATE TABLE session_attachments (
    id text NOT NULL,
    user_id text NOT NULL,
    bot_id text,
    session_id text,
    message_id text,
    file_object_id text NOT NULL,
    file_batch_id text NOT NULL,
    file_upload_id text NOT NULL,
    filename text NOT NULL,
    mime_type text NOT NULL,
    size_bytes bigint NOT NULL,
    kind text NOT NULL,
    created_at timestamptz DEFAULT now() NOT NULL,
    client_upload_id text,
    upload_digest text,
    deleting boolean DEFAULT false NOT NULL,
    CONSTRAINT session_attachments_check CHECK (((session_id IS NULL) OR (bot_id IS NOT NULL))),
    CONSTRAINT session_attachments_check1 CHECK (((message_id IS NULL) OR (session_id IS NOT NULL))),
    CONSTRAINT session_attachments_kind_check CHECK ((kind = ANY (ARRAY['image'::text, 'file'::text]))),
    CONSTRAINT session_attachments_size_bytes_check CHECK (((size_bytes > 0) AND (size_bytes <= 20971520))),
    CONSTRAINT session_attachments_file_object_id_key UNIQUE (file_object_id),
    CONSTRAINT session_attachments_pkey PRIMARY KEY (id)
);

-- Work items, workers, durable commands and cleanup

CREATE TABLE items (
    user_id text NOT NULL,
    id text NOT NULL,
    project_id text,
    title text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    status text DEFAULT 'todo'::text NOT NULL,
    decision text DEFAULT ''::text NOT NULL,
    question_card jsonb,
    bot_id text DEFAULT ''::text NOT NULL,
    session_id text DEFAULT ''::text NOT NULL,
    summary text DEFAULT ''::text NOT NULL,
    created_at timestamptz DEFAULT now() NOT NULL,
    updated_at timestamptz DEFAULT now() NOT NULL,
    closed_at timestamptz,
    code text NOT NULL,
    source_turn_id text,
    done_means text NOT NULL DEFAULT '',
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    epoch bigint NOT NULL DEFAULT 1 CHECK (epoch > 0),
    completion_note text NOT NULL DEFAULT '',
    cancel_reason text NOT NULL DEFAULT '',
    last_activity_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT items_code_key UNIQUE (code),
    CONSTRAINT items_status_check CHECK (status IN ('planned','todo','doing','needs-you','done','canceled','blocked')),
    CONSTRAINT items_pkey PRIMARY KEY (user_id, id)
);

-- Decisions own the outcome. Message cards are backwards-compatible views.
CREATE UNIQUE INDEX session_account ON bot_sessions(user_id,id);
CREATE TABLE decisions (
    user_id text NOT NULL,
    id text NOT NULL,
    task_id text NOT NULL,
    task_epoch bigint NOT NULL CHECK (task_epoch>0),
    session_id text NOT NULL,
    turn_id text,
    kind text NOT NULL,
    target_kind text NOT NULL,
    target_id text NOT NULL,
    intent_key text NOT NULL,
    target_digest text NOT NULL,
    payload_json jsonb NOT NULL CHECK (jsonb_typeof(payload_json)='object'),
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','accepted','declined','expired','revoked')),
    revision bigint NOT NULL DEFAULT 1 CHECK (revision>0),
    expires_at timestamptz,
    decided_by text,
    decided_at timestamptz,
    result_ref text,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (user_id,id),
    UNIQUE (user_id,intent_key),
    FOREIGN KEY (user_id,task_id) REFERENCES items(user_id,id) ON DELETE CASCADE,
    FOREIGN KEY (user_id,session_id) REFERENCES bot_sessions(user_id,id) ON DELETE CASCADE
);
CREATE INDEX decisions_task ON decisions(user_id,task_id,status,created_at DESC);
CREATE INDEX decisions_session ON decisions(user_id,session_id) WHERE status='pending';
-- Only committed facts own a reminder. The view lease is transient, never an inbox.
CREATE UNLOGGED TABLE notification_views (
    user_id text NOT NULL, installation text NOT NULL, scene text NOT NULL, generation text NOT NULL,
    seq bigint NOT NULL DEFAULT 0, visible_session_id text, valid_until timestamptz,
    connected_until timestamptz NOT NULL,
    PRIMARY KEY(user_id,installation,scene), UNIQUE(user_id,generation)
);
CREATE INDEX notification_views_session ON notification_views(user_id,visible_session_id,valid_until);

CREATE TABLE notification_intents (
    notice_id text PRIMARY KEY DEFAULT replace(gen_random_uuid()::text,'-',''),
    user_id text NOT NULL,
    visible_session_id text NOT NULL,
    logical_turn text NOT NULL,
    notification_group text NOT NULL,
    message_id text,
    decisions jsonb NOT NULL DEFAULT '{}',
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    due_at timestamptz DEFAULT clock_timestamp(),
    attempts integer NOT NULL DEFAULT 0,
    desktop_at timestamptz,
    desktop_event_id bigint,
    suppressed_at timestamptz,
    pushed_at timestamptz,
    idempotency_key text,
    UNIQUE(user_id,visible_session_id,notification_group),
    FOREIGN KEY(user_id,visible_session_id) REFERENCES bot_sessions(user_id,id) ON DELETE CASCADE
);
CREATE INDEX notification_due ON notification_intents(due_at) WHERE due_at IS NOT NULL;
CREATE INDEX notification_replay ON notification_intents(user_id,desktop_at) WHERE desktop_event_id IS NOT NULL;
CREATE INDEX notification_turn ON notification_intents(user_id,visible_session_id,logical_turn,created_at DESC);

CREATE FUNCTION notify_committed() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    uid text; sid text := NEW.session_id; logical text; grouping text;
    cards jsonb := '{}'; msg text; prior notification_intents; is_card boolean := TG_TABLE_NAME='decisions';
BEGIN
    IF is_card THEN
        IF NEW.status<>'pending' OR NEW.expires_at<=clock_timestamp() THEN RETURN NULL; END IF;
        cards := jsonb_build_object(NEW.id,NEW.revision);
    ELSE
        IF NEW.role<>'assistant' OR NEW.status<>'sent' OR NEW.interrupted OR NEW.webhook_origin
           OR NEW.question_card IS NOT NULL OR NEW.turn_id IS NULL
           OR (NEW.content !~ '[^[:space:]]' AND NEW.attachment_count=0)
           OR NEW.queue_input ?| ARRAY['failed_source','device_handoff'] THEN RETURN NULL; END IF;
        msg := NEW.id;
    END IF;
    SELECT user_id INTO uid FROM bot_sessions WHERE id=sid AND connector_kind IS NULL AND deleting_at IS NULL;
    IF uid IS NULL THEN RETURN NULL; END IF;
    SELECT coalesce(nullif(queue_input->>'activity_turn_id',''),id) INTO logical
        FROM session_messages WHERE session_id=sid AND turn_id=NEW.turn_id AND role='user' LIMIT 1;
    logical := coalesce(logical,nullif(NEW.turn_id,''),NEW.id);
    SELECT * INTO prior FROM notification_intents WHERE user_id=uid AND visible_session_id=sid
        AND logical_turn=logical ORDER BY created_at DESC LIMIT 1 FOR UPDATE;
    grouping := coalesce(prior.notification_group,logical);
    IF is_card AND prior.decisions<>'{}' AND NOT EXISTS (
        SELECT FROM decisions d WHERE d.user_id=uid AND d.session_id=sid AND d.status='pending'
        AND prior.decisions->>d.id=d.revision::text AND (d.expires_at IS NULL OR d.expires_at>now())
    ) THEN grouping := logical||':'||NEW.id; END IF;
    INSERT INTO notification_intents(user_id,visible_session_id,logical_turn,notification_group,message_id,decisions,due_at)
    VALUES(uid,sid,logical,grouping,msg,cards,clock_timestamp()+CASE WHEN is_card THEN interval '0' ELSE interval '500 milliseconds' END)
    ON CONFLICT(user_id,visible_session_id,notification_group) DO UPDATE SET
        decisions=notification_intents.decisions||excluded.decisions,
        message_id=coalesce(excluded.message_id,notification_intents.message_id),
        due_at=CASE WHEN notification_intents.pushed_at IS NULL AND notification_intents.desktop_at IS NULL
                    AND notification_intents.suppressed_at IS NULL THEN least(notification_intents.due_at,excluded.due_at)
                    ELSE notification_intents.due_at END;
    RETURN NULL;
END $$;
CREATE TRIGGER decision_notice AFTER INSERT ON decisions FOR EACH ROW EXECUTE FUNCTION notify_committed();
CREATE TRIGGER message_notice AFTER INSERT ON session_messages FOR EACH ROW EXECUTE FUNCTION notify_committed();
CREATE FUNCTION settle_notice() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    WITH closed AS (
      UPDATE notification_intents n SET desktop_event_id=NULL
      WHERE n.user_id=NEW.user_id AND n.visible_session_id=NEW.session_id
        AND n.decisions ? NEW.id AND n.desktop_event_id IS NOT NULL
        AND NOT EXISTS (SELECT FROM decisions d WHERE d.user_id=n.user_id AND d.session_id=n.visible_session_id
          AND d.status='pending' AND n.decisions->>d.id=d.revision::text)
      RETURNING n.user_id,n.visible_session_id,n.notice_id
    ) INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
      SELECT 'notice.closed',user_id,'session',visible_session_id,jsonb_build_object('notice_id',notice_id) FROM closed;
    UPDATE notification_intents n SET due_at=NULL
    WHERE n.user_id=NEW.user_id AND n.visible_session_id=NEW.session_id AND n.decisions ? NEW.id AND n.due_at IS NOT NULL
      AND (n.message_id IS NULL OR n.suppressed_at IS NOT NULL)
      AND NOT EXISTS (SELECT FROM decisions d WHERE d.user_id=n.user_id AND d.session_id=n.visible_session_id
          AND d.status='pending' AND n.decisions->>d.id=d.revision::text);
    RETURN NULL;
END $$;
CREATE TRIGGER decision_notice_settled AFTER UPDATE OF status ON decisions FOR EACH ROW
    WHEN (OLD.status='pending' AND NEW.status<>'pending') EXECUTE FUNCTION settle_notice();


CREATE TABLE admissions (
    user_id text NOT NULL,
    id text NOT NULL,
    channel text NOT NULL,
    origin text NOT NULL,
    source_id text NOT NULL,
    parent_admission_id text,
    actor text NOT NULL,
    audience text NOT NULL,
    bot_id text NOT NULL,
    session_id text NOT NULL,
    task_id text NOT NULL,
    task_epoch bigint NOT NULL CHECK (task_epoch>0),
    decision_id text,
    scope_json jsonb NOT NULL CHECK (jsonb_typeof(scope_json)='object'),
    policy_version integer NOT NULL DEFAULT 1,
    status text NOT NULL CHECK (status IN ('pending','active','declined','expired','revoked','approved')),
    expires_at timestamptz,
    revoked_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (user_id,id),
    outcome text CHECK (outcome IN ('succeeded','failed','stopped')),
    result_message_id text,
    finalized_at timestamptz,
    UNIQUE (user_id,channel,source_id),
    UNIQUE (user_id,parent_admission_id),
    CONSTRAINT admissions_authority CHECK (decision_id IS NOT NULL OR (channel IN ('im','webhook') AND parent_admission_id IS NULL
        AND policy_version=2 AND scope_json->>'mode' IN ('bot_judged','full_trust') AND status NOT IN ('pending','approved')) IS TRUE),
    FOREIGN KEY (user_id,task_id) REFERENCES items(user_id,id) ON DELETE CASCADE,
    FOREIGN KEY (user_id,bot_id,session_id) REFERENCES bot_sessions(user_id,bot_id,id) ON DELETE CASCADE,
    FOREIGN KEY (user_id,decision_id) REFERENCES decisions(user_id,id) ON DELETE CASCADE,
    FOREIGN KEY (user_id,parent_admission_id) REFERENCES admissions(user_id,id) ON DELETE CASCADE
);
CREATE INDEX admissions_unfinished ON admissions(created_at) WHERE policy_version=2 AND finalized_at IS NULL AND parent_admission_id IS NULL;
CREATE INDEX admissions_task ON admissions(user_id,task_id,task_epoch);

CREATE TABLE task_events (
    user_id text NOT NULL,
    task_id text NOT NULL,
    seq bigint GENERATED ALWAYS AS IDENTITY,
    epoch bigint NOT NULL,
    activity_id text,
    activity_type text,
    actor_kind text NOT NULL,
    actor_id text NOT NULL DEFAULT '',
    event_type text NOT NULL,
    summary text NOT NULL DEFAULT '',
    evidence_ref text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (user_id,task_id,seq),
    FOREIGN KEY (user_id,task_id) REFERENCES items(user_id,id) ON DELETE CASCADE
);

CREATE TABLE memory_revisions (
    user_id text NOT NULL,
    bot_id text NOT NULL,
    entry_id text NOT NULL,
    revision bigint NOT NULL CHECK (revision>0),
    topic text NOT NULL DEFAULT '',
    section_id text NOT NULL DEFAULT '',
    position integer NOT NULL DEFAULT 0,
    body text NOT NULL,
    source_kind text NOT NULL,
    evidence_ref text NOT NULL DEFAULT '',
    owner_locked boolean NOT NULL DEFAULT false,
    status text NOT NULL CHECK (status IN ('current','superseded','retracted')),
    retract_reason text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (user_id,bot_id,entry_id,revision),
    FOREIGN KEY (user_id,bot_id) REFERENCES bots(user_id,id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX memory_current ON memory_revisions(user_id,bot_id,entry_id) WHERE status='current';
CREATE INDEX memory_topics ON memory_revisions(user_id,bot_id,topic,position) WHERE status='current';

CREATE TABLE memory_topic_names (
    user_id text NOT NULL,
    bot_id text NOT NULL,
    topic text NOT NULL CHECK (topic ~ '^[a-z0-9][a-z0-9_-]{0,47}$'),
    name text NOT NULL CHECK (name <> '' AND name IS NFC NORMALIZED),
    PRIMARY KEY(user_id,bot_id,topic),
    UNIQUE(user_id,bot_id,name),
    FOREIGN KEY(user_id,bot_id) REFERENCES bots(user_id,id) ON DELETE CASCADE
);

CREATE TABLE memory_upkeep_state (
    user_id text NOT NULL,
    bot_id text NOT NULL,
    pressure_hash text NOT NULL,
    task_seq bigint NOT NULL,
    PRIMARY KEY(user_id,bot_id),
    FOREIGN KEY(user_id,bot_id) REFERENCES bots(user_id,id) ON DELETE CASCADE
);

-- Exclude Markdown decoration, generated dates, spacing and topic pointers.
-- Hash whole sections and individual lines, so moving a fact cannot revive it.
CREATE FUNCTION memory_keys(body text) RETURNS SETOF bytea
LANGUAGE sql IMMUTABLE STRICT AS $$
    WITH lines AS (
        SELECT n, lower(regexp_replace(regexp_replace(regexp_replace(
            v, '^[[:space:]]*([-*][[:space:]]+)?([0-9]{4}-[0-9]{2}-[0-9]{2}[[:space:]]+)?', ''),
            '[[:space:]]*\((?:详见|see) memory/[-_a-z0-9]+\.md\)[[:space:]]*$', ''),
            '[[:space:]　]+', '', 'g')) AS value
        FROM regexp_split_to_table(body, E'\n') WITH ORDINALITY AS l(v,n)
        WHERE v !~ '^#{1,6}[[:space:]]'
    ), keys AS (
        SELECT value FROM lines UNION SELECT string_agg(value,'' ORDER BY n) FROM lines
    )
    SELECT sha256(convert_to(value,'UTF8')) FROM keys WHERE value <> ''
$$;

CREATE TABLE memory_tombstones (
    user_id text NOT NULL,
    bot_id text NOT NULL,
    entry_id text NOT NULL,
    revision bigint NOT NULL,
    fingerprint bytea NOT NULL,
    withdrawn_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY(user_id,bot_id,fingerprint,entry_id,revision),
    FOREIGN KEY(user_id,bot_id,entry_id,revision) REFERENCES memory_revisions(user_id,bot_id,entry_id,revision) ON DELETE CASCADE
);
CREATE INDEX memory_withdrawals ON memory_tombstones(user_id,bot_id,withdrawn_at DESC);

CREATE TABLE workers (
    task_epoch bigint,
    user_id text NOT NULL,
    id text NOT NULL,
    bot_id text NOT NULL,
    user_subject text NOT NULL,
    project_id text,
    node_id text NOT NULL,
    engine text NOT NULL,
    task text NOT NULL,
    local_path text DEFAULT ''::text NOT NULL,
    status text DEFAULT 'queued'::text NOT NULL,
    log_summary text DEFAULT ''::text NOT NULL,
    created_at timestamptz DEFAULT now() NOT NULL,
    updated_at timestamptz DEFAULT now() NOT NULL,
    model text DEFAULT ''::text NOT NULL,
    thinking text DEFAULT ''::text NOT NULL,
    session_id text,
    message_id text,
    pending_question jsonb,
    pending_question_id text,
    resume_history jsonb DEFAULT '[]'::jsonb NOT NULL,
    session_ref text DEFAULT ''::text NOT NULL,
    collaboration_id text,
    root_origin text NOT NULL DEFAULT 'schedule'::text CHECK (root_origin IN ('owner_workbench','external_im','external_webhook','schedule','memory_upkeep','business_event')),
    task_id text,
    auth_kind text NOT NULL DEFAULT '',
    FOREIGN KEY (user_id,collaboration_id) REFERENCES task_cards(user_id,id) ON DELETE SET NULL (collaboration_id),
    task_title text DEFAULT ''::text NOT NULL,
    task_description text DEFAULT ''::text NOT NULL,
    started_at timestamptz,
    CONSTRAINT workers_pending_question_check CHECK ((((status = 'waiting_user'::text) AND (pending_question IS NOT NULL) AND (pending_question_id IS NOT NULL) AND (jsonb_typeof(pending_question) = 'object'::text) AND (pending_question_id ~ '^[a-f0-9]{32}$'::text)) OR ((status <> 'waiting_user'::text) AND (pending_question IS NULL) AND (pending_question_id IS NULL)))),
    CONSTRAINT workers_resume_history_check CHECK ((jsonb_typeof(resume_history) = 'array'::text)),
    CONSTRAINT workers_status_check CHECK ((status = ANY (ARRAY['queued'::text, 'running'::text, 'waiting_user'::text, 'succeeded'::text, 'failed'::text, 'canceled'::text]))),
    CONSTRAINT workers_thinking_check CHECK ((thinking = ANY (ARRAY[''::text, 'off'::text, 'minimal'::text, 'low'::text, 'medium'::text, 'high'::text, 'xhigh'::text, 'max'::text]))),
    CONSTRAINT workers_pkey PRIMARY KEY (user_id, id)
);

-- A device report is an attachment of one task activity, never a snapshot
-- field. Uploads become readable atomically with the terminal result.
CREATE TABLE task_reports (
    user_id text NOT NULL,
    report_id text NOT NULL,
    task_id text NOT NULL,
    worker_id text NOT NULL,
    bot_id text NOT NULL,
    session_id text,
    task_epoch bigint NOT NULL,
    reserved_bytes bigint NOT NULL CHECK (reserved_bytes>0),
    digest text,
    filename text NOT NULL,
    summary text NOT NULL DEFAULT '',
    size_bytes bigint NOT NULL DEFAULT 0 CHECK (size_bytes >= 0),
    report_chars bigint NOT NULL DEFAULT 0 CHECK (report_chars >= 0),
    received_bytes bigint NOT NULL DEFAULT 0,
    connection_id text,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY(user_id,report_id),
    UNIQUE(user_id,worker_id),
    CHECK (received_bytes BETWEEN 0 AND reserved_bytes),
    CHECK ((connection_id IS NOT NULL AND digest IS NULL) OR
           (connection_id IS NULL AND received_bytes=reserved_bytes AND digest IS NOT NULL AND length(digest)=64)),
    FOREIGN KEY(user_id,bot_id) REFERENCES bots(user_id,id) ON DELETE CASCADE,
    FOREIGN KEY(user_id,task_id) REFERENCES items(user_id,id) ON DELETE CASCADE
);
CREATE INDEX task_reports_task ON task_reports(user_id,task_id,created_at DESC);

CREATE TABLE task_report_chunks (
    user_id text NOT NULL,
    report_id text NOT NULL,
    char_offset bigint NOT NULL,
    body text NOT NULL,
    PRIMARY KEY(user_id,report_id,char_offset),
    FOREIGN KEY(user_id,report_id) REFERENCES task_reports(user_id,report_id) ON DELETE CASCADE
);

-- Chunk ownership and quota release are transactional. Keep only an opaque
-- tombstone for reconciliation, never an object or account identifier.
CREATE TABLE task_report_releases (
    report_id text PRIMARY KEY,
    released_bytes bigint NOT NULL,
    released_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE FUNCTION record_task_report_release() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO task_report_releases(report_id,released_bytes)
        VALUES(OLD.report_id,OLD.reserved_bytes);
    RETURN OLD;
END $$;
CREATE TRIGGER record_task_report_release AFTER DELETE ON task_reports
    FOR EACH ROW EXECUTE FUNCTION record_task_report_release();

CREATE FUNCTION discard_partial_task_report() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM task_reports WHERE user_id=OLD.user_id AND worker_id=OLD.id AND connection_id IS NOT NULL;
    RETURN OLD;
END $$;
CREATE TRIGGER discard_interrupted_upload AFTER DELETE ON workers
    FOR EACH ROW EXECUTE FUNCTION discard_partial_task_report();
CREATE TRIGGER discard_partial_task_report AFTER UPDATE OF status ON workers
    FOR EACH ROW WHEN (NEW.status NOT IN ('queued','running')) EXECUTE FUNCTION discard_partial_task_report();

CREATE TABLE worker_skills (
    user_id text NOT NULL,
    worker_id text NOT NULL,
    skill_id text NOT NULL,
    version integer NOT NULL,
    CONSTRAINT worker_skills_pkey PRIMARY KEY (user_id, worker_id, skill_id)
);

CREATE TABLE worker_workspace_cleanups (
    user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    worker_id text NOT NULL,
    remove_workspace boolean NOT NULL,
    PRIMARY KEY(user_id,worker_id)
);

CREATE TABLE worker_commands (
    id text NOT NULL,
    user_id text NOT NULL,
    node_id text NOT NULL,
    worker_id text NOT NULL,
    command_type text NOT NULL,
    decision_id text DEFAULT ''::text NOT NULL,
    payload jsonb NOT NULL,
    created_at timestamptz DEFAULT now() NOT NULL,
    delivered_at timestamptz,
    started_at timestamptz,
    CONSTRAINT worker_commands_command_type_check CHECK ((command_type = ANY (ARRAY['worker_resume'::text, 'worker_cancel'::text]))),
    CONSTRAINT worker_commands_pkey PRIMARY KEY (id),
    CONSTRAINT worker_commands_worker_id_command_type_decision_id_key UNIQUE (worker_id, command_type, decision_id)
);

-- Connectors and inbound webhooks

CREATE TABLE connectors (
    user_id text NOT NULL,
    id text NOT NULL,
    kind text NOT NULL,
    name text NOT NULL,
    app_id text DEFAULT ''::text NOT NULL,
    secret_ciphertext text DEFAULT ''::text NOT NULL,
    enabled boolean DEFAULT false NOT NULL,
    config jsonb DEFAULT '{}'::jsonb NOT NULL,
    last_tested_at timestamptz,
    last_test_ok boolean,
    last_test_error text DEFAULT ''::text NOT NULL,
    updated_at timestamptz DEFAULT now() NOT NULL,
    bot_id text NOT NULL,
    public_id text UNIQUE,
    inbound_secret_ciphertext text NOT NULL DEFAULT '',
    inbound_secret_hint text NOT NULL DEFAULT '',
    callback_secret_ciphertext text NOT NULL DEFAULT '',
    default_session_id text,
    last_called_at timestamptz,
    last_signature_valid boolean,
    last_status text NOT NULL DEFAULT '',
    last_session_id text,
    last_delivery_id text,
    total_calls integer NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(),
    trust_mode text NOT NULL DEFAULT 'require_approval' CHECK (trust_mode IN ('require_approval','bot_judged','full_trust')),
    policy_revision bigint NOT NULL DEFAULT 1 CHECK (policy_revision>0),
    bound_sender text NOT NULL DEFAULT '',
    bound_chat text NOT NULL DEFAULT '',
    CONSTRAINT connectors_verified_sender CHECK (trust_mode<>'full_trust' OR (kind IN ('feishu','wechat') AND app_id<>'' AND bound_sender<>'' AND bound_chat<>'')),
    UNIQUE(user_id,bot_id,id),
    CONSTRAINT connector_webhook_direction CHECK (kind<>'webhook' OR config @> '{"inbound_enabled":true}' OR config @> '{"outbound_enabled":true}'),
    CONSTRAINT connector_webhook_identity CHECK ((public_id IS NULL OR (kind='webhook' AND inbound_secret_ciphertext<>'')) AND
        (kind<>'webhook' OR NOT config @> '{"inbound_enabled":true}' OR public_id IS NOT NULL)),
    CONSTRAINT connectors_supported_kind_check CHECK ((kind = ANY (ARRAY['feishu'::text, 'wechat'::text, 'webhook'::text]))),
    CONSTRAINT connectors_pkey PRIMARY KEY (user_id, id)
);

CREATE TABLE connector_webhook_queue (
    id bigint GENERATED ALWAYS AS IDENTITY,
    user_id text NOT NULL,
    connector_id text NOT NULL,
    event text NOT NULL,
    payload jsonb NOT NULL,
    CONSTRAINT connector_webhook_queue_pkey PRIMARY KEY (id)
);

CREATE TABLE bot_webhook_admissions (
    user_id text NOT NULL,
    webhook_id text NOT NULL,
    called_at timestamptz NOT NULL
);

CREATE TABLE bot_webhook_deliveries (
    id text NOT NULL,
    webhook_id text NOT NULL,
    user_id text NOT NULL,
    bot_id text NOT NULL,
    delivery_id text DEFAULT ''::text NOT NULL,
    event_key text DEFAULT ''::text NOT NULL,
    session_id text,
    status text NOT NULL,
    signature_valid boolean DEFAULT false NOT NULL,
    is_sample boolean DEFAULT false NOT NULL,
    payload_preview text DEFAULT ''::text NOT NULL,
    error_message text DEFAULT ''::text NOT NULL,
    callback_status text DEFAULT ''::text NOT NULL,
    created_at timestamptz DEFAULT now() NOT NULL,
    completed_at timestamptz,
    adapter text DEFAULT 'standard'::text NOT NULL,
    permission text DEFAULT 'analyze_only'::text NOT NULL,
    message_id text,
    summary text DEFAULT ''::text NOT NULL,
    needs_attention boolean DEFAULT false NOT NULL,
    admission_id text,
    request_digest text NOT NULL DEFAULT '',
    final_reply text NOT NULL DEFAULT '',
    FOREIGN KEY(user_id,admission_id) REFERENCES admissions(user_id,id) ON DELETE SET NULL (admission_id),
    CONSTRAINT bot_webhook_deliveries_permission_check CHECK ((permission = ANY (ARRAY['analyze_only'::text, 'auto_dispatch'::text]))),
    CONSTRAINT bot_webhook_deliveries_pkey PRIMARY KEY (id)
);

CREATE TABLE bot_webhook_event_sessions (
    webhook_id text NOT NULL,
    event_key text NOT NULL,
    session_id text NOT NULL,
    updated_at timestamptz DEFAULT now() NOT NULL,
    user_id text NOT NULL,
    CONSTRAINT bot_webhook_event_sessions_pkey PRIMARY KEY (webhook_id, event_key)
);

-- Notifications and scheduled tasks

CREATE TABLE user_notifications (
    user_id text NOT NULL,
    id text NOT NULL,
    kind text NOT NULL,
    title text NOT NULL,
    title_en text DEFAULT ''::text NOT NULL,
    message text NOT NULL,
    message_en text DEFAULT ''::text NOT NULL,
    error_code text DEFAULT ''::text NOT NULL,
    resource_type text DEFAULT ''::text NOT NULL,
    resource_id text DEFAULT ''::text NOT NULL,
    resource_name text DEFAULT ''::text NOT NULL,
    retry_action text DEFAULT ''::text NOT NULL,
    retry_payload jsonb DEFAULT '{}'::jsonb NOT NULL,
    status text DEFAULT 'pending'::text NOT NULL,
    attempts integer DEFAULT 1 NOT NULL,
    created_at timestamptz DEFAULT now() NOT NULL,
    updated_at timestamptz DEFAULT now() NOT NULL,
    resolved_at timestamptz,
    CONSTRAINT user_notifications_status_check CHECK ((status = ANY (ARRAY['pending'::text, 'resolved'::text, 'dismissed'::text]))),
    CONSTRAINT user_notifications_pkey PRIMARY KEY (user_id, id)
);

CREATE TABLE scheduled_tasks (
    user_id text NOT NULL,
    id text NOT NULL,
    creator_bot_id text,
    creator_bot_name text DEFAULT ''::text NOT NULL,
    executor_bot_id text NOT NULL,
    executor_bot_name text DEFAULT ''::text NOT NULL,
    session_id text,
    schedule_kind text NOT NULL,
    cron_expr text DEFAULT ''::text NOT NULL,
    interval_seconds bigint DEFAULT 0 NOT NULL,
    timezone text DEFAULT 'Asia/Shanghai'::text NOT NULL,
    run_at timestamptz,
    content text NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    status text DEFAULT 'active'::text NOT NULL,
    next_run_at timestamptz,
    last_run_at timestamptz,
    last_run_status text DEFAULT ''::text NOT NULL,
    last_error text DEFAULT ''::text NOT NULL,
    consecutive_failures integer DEFAULT 0 NOT NULL,
    running_at timestamptz,
    created_at timestamptz DEFAULT now() NOT NULL,
    updated_at timestamptz DEFAULT now() NOT NULL,
    task_id text NOT NULL,
    rule_revision bigint NOT NULL DEFAULT 1,
    UNIQUE(user_id,task_id),
    FOREIGN KEY(user_id,task_id) REFERENCES items(user_id,id) ON DELETE CASCADE,
    CONSTRAINT scheduled_tasks_consecutive_failures_check CHECK ((consecutive_failures >= 0)),
    CONSTRAINT scheduled_tasks_content_check CHECK (((char_length(TRIM(BOTH FROM content)) >= 1) AND (char_length(TRIM(BOTH FROM content)) <= 4000))),
    CONSTRAINT scheduled_tasks_last_run_status_check CHECK ((last_run_status = ANY (ARRAY[''::text, 'running'::text, 'succeeded'::text, 'failed'::text, 'skipped_overlap'::text]))),
    CONSTRAINT scheduled_tasks_schedule_kind_check CHECK ((schedule_kind = ANY (ARRAY['cron'::text, 'interval'::text, 'once'::text]))),
    CONSTRAINT scheduled_tasks_status_check CHECK ((status = ANY (ARRAY['active'::text, 'paused'::text, 'completed'::text]))),
    CONSTRAINT scheduled_tasks_pkey PRIMARY KEY (user_id, id)
);

CREATE TABLE schedule_run_requests (
    user_id text NOT NULL,
    schedule_id text NOT NULL,
    retry boolean DEFAULT false NOT NULL,
    requested_at timestamptz DEFAULT clock_timestamp() NOT NULL,
    request_id text NOT NULL DEFAULT replace(gen_random_uuid()::text,'-',''),
    CONSTRAINT schedule_run_requests_pkey PRIMARY KEY (user_id, schedule_id)
);

-- Platform settings and cloud storage

CREATE TABLE platform_settings (
    key text NOT NULL,
    value text NOT NULL,
    updated_at timestamptz DEFAULT now() NOT NULL,
    default_cloud_storage_quota_bytes bigint DEFAULT 5368709120 NOT NULL CHECK (default_cloud_storage_quota_bytes BETWEEN 67108864 AND 10995116277760),
    CONSTRAINT platform_settings_pkey PRIMARY KEY (key)
);

INSERT INTO platform_settings(key,value) VALUES ('cloud_storage','{}'), ('user_managed_models','true');

-- Committed events and workspace delta checkpoints

CREATE TABLE event_outbox (
    event_id bigint GENERATED ALWAYS AS IDENTITY,
    type text NOT NULL,
    user_id text NOT NULL,
    resource_type text NOT NULL,
    resource_id text NOT NULL,
    occurred_at timestamptz DEFAULT clock_timestamp() NOT NULL,
    payload jsonb NOT NULL,
    CONSTRAINT event_outbox_durable_chat CHECK ((type !~~ 'chat.stream.%'::text)),
    CONSTRAINT event_outbox_pkey PRIMARY KEY (event_id)
);

CREATE TABLE workspace_change_log (
    event_id bigint NOT NULL,
    user_id text NOT NULL,
    transaction_id xid8 NOT NULL,
    type text NOT NULL,
    resource_type text NOT NULL,
    resource_id text NOT NULL,
    session_id text,
    CONSTRAINT workspace_change_log_pkey PRIMARY KEY (event_id)
);

CREATE TABLE workspace_sync_meta (
    singleton boolean NOT NULL,
    generation uuid DEFAULT gen_random_uuid() NOT NULL,
    checkpoint pg_snapshot DEFAULT pg_current_snapshot() NOT NULL,
    checkpoint_at timestamptz DEFAULT clock_timestamp() NOT NULL,
    CONSTRAINT workspace_sync_meta_singleton_check CHECK (singleton),
    CONSTRAINT workspace_sync_meta_pkey PRIMARY KEY (singleton)
);

ALTER TABLE workers ADD FOREIGN KEY (user_id,task_id) REFERENCES items(user_id,id) ON DELETE SET NULL (task_id);
ALTER TABLE task_cards ADD FOREIGN KEY (user_id,task_id) REFERENCES items(user_id,id) ON DELETE SET NULL (task_id);

-- Foreign keys (including cyclic references), after all tables exist.

ALTER TABLE ONLY agent_nodes
    ADD CONSTRAINT agent_nodes_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY bot_sessions
    ADD CONSTRAINT bot_sessions_user_id_bot_id_fkey FOREIGN KEY (user_id, bot_id) REFERENCES bots(user_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY bot_skills
    ADD CONSTRAINT bot_skills_user_id_bot_id_fkey FOREIGN KEY (user_id, bot_id) REFERENCES bots(user_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY bot_skills
    ADD CONSTRAINT bot_skills_user_id_skill_id_fkey FOREIGN KEY (user_id, skill_id) REFERENCES skills(user_id, id);

ALTER TABLE ONLY bot_webhook_admissions
    ADD CONSTRAINT bot_webhook_admissions_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY bot_webhook_deliveries
    ADD CONSTRAINT bot_webhook_deliveries_webhook_id_fkey FOREIGN KEY (user_id,bot_id,webhook_id) REFERENCES connectors(user_id,bot_id,id) ON DELETE CASCADE;

ALTER TABLE ONLY bot_webhook_event_sessions
    ADD CONSTRAINT bot_webhook_event_sessions_webhook_id_fkey FOREIGN KEY (user_id,webhook_id) REFERENCES connectors(user_id,id) ON DELETE CASCADE;

ALTER TABLE ONLY bots
    ADD CONSTRAINT bots_user_id_default_node_id_fkey FOREIGN KEY (user_id, default_node_id) REFERENCES agent_nodes(user_id, id);

ALTER TABLE ONLY bots
    ADD CONSTRAINT bots_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY bots
    ADD CONSTRAINT bots_user_id_group_id_fkey FOREIGN KEY (user_id, group_id) REFERENCES project_groups(user_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY bots
    ADD CONSTRAINT bots_user_id_project_id_fkey FOREIGN KEY (user_id, project_id) REFERENCES projects(user_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY connector_webhook_queue
    ADD CONSTRAINT connector_webhook_queue_user_id_connector_id_fkey FOREIGN KEY (user_id, connector_id) REFERENCES connectors(user_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY connectors ADD FOREIGN KEY (user_id,bot_id) REFERENCES bots(user_id,id) ON DELETE CASCADE;

ALTER TABLE ONLY connectors
    ADD CONSTRAINT connectors_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY deleted_node_sessions
    ADD CONSTRAINT deleted_node_sessions_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY device_session_audit
    ADD CONSTRAINT device_session_audit_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY items
    ADD CONSTRAINT items_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY items
    ADD CONSTRAINT items_user_id_project_id_fkey FOREIGN KEY (user_id, project_id) REFERENCES projects(user_id, id) ON DELETE SET NULL (project_id);

ALTER TABLE ONLY node_agents
    ADD CONSTRAINT node_agents_user_id_node_id_fkey FOREIGN KEY (user_id, node_id) REFERENCES agent_nodes(user_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY project_bots
    ADD CONSTRAINT project_bots_user_id_bot_id_fkey FOREIGN KEY (user_id, bot_id) REFERENCES bots(user_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY project_bots
    ADD CONSTRAINT project_bots_user_id_project_id_fkey FOREIGN KEY (user_id, project_id) REFERENCES projects(user_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY project_code_counters
    ADD CONSTRAINT project_code_counters_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY project_group_bots
    ADD CONSTRAINT project_group_bots_user_id_bot_id_fkey FOREIGN KEY (user_id, bot_id) REFERENCES bots(user_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY project_group_bots
    ADD CONSTRAINT project_group_bots_user_id_group_id_fkey FOREIGN KEY (user_id, group_id) REFERENCES project_groups(user_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY project_groups
    ADD CONSTRAINT project_groups_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY project_groups
    ADD CONSTRAINT project_groups_user_id_manager_bot_id_fkey FOREIGN KEY (user_id, manager_bot_id) REFERENCES bots(user_id, id) DEFERRABLE INITIALLY DEFERRED;

ALTER TABLE ONLY project_nodes
    ADD CONSTRAINT project_nodes_user_id_node_id_fkey FOREIGN KEY (user_id, node_id) REFERENCES agent_nodes(user_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY project_nodes
    ADD CONSTRAINT project_nodes_user_id_project_id_fkey FOREIGN KEY (user_id, project_id) REFERENCES projects(user_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY projects
    ADD CONSTRAINT projects_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY projects
    ADD CONSTRAINT projects_user_id_group_id_fkey FOREIGN KEY (user_id, group_id) REFERENCES project_groups(user_id, id);

ALTER TABLE ONLY schedule_run_requests
    ADD CONSTRAINT schedule_run_requests_user_id_schedule_id_fkey FOREIGN KEY (user_id, schedule_id) REFERENCES scheduled_tasks(user_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY scheduled_tasks
    ADD CONSTRAINT scheduled_tasks_session_id_fkey FOREIGN KEY (session_id) REFERENCES bot_sessions(id) ON DELETE SET NULL;

ALTER TABLE ONLY scheduled_tasks
    ADD CONSTRAINT scheduled_tasks_user_id_creator_bot_id_fkey FOREIGN KEY (user_id, creator_bot_id) REFERENCES bots(user_id, id) ON DELETE SET NULL (creator_bot_id);

ALTER TABLE ONLY scheduled_tasks
    ADD CONSTRAINT scheduled_tasks_user_id_executor_bot_id_fkey FOREIGN KEY (user_id, executor_bot_id) REFERENCES bots(user_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY scheduled_tasks
    ADD CONSTRAINT scheduled_tasks_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY session_attachments
    ADD CONSTRAINT session_attachments_session_id_fkey FOREIGN KEY (session_id) REFERENCES bot_sessions(id) ON DELETE CASCADE;

ALTER TABLE ONLY session_attachments
    ADD CONSTRAINT session_attachments_user_id_bot_id_fkey FOREIGN KEY (user_id, bot_id) REFERENCES bots(user_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY session_attachments
    ADD CONSTRAINT session_attachments_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY session_messages
    ADD CONSTRAINT session_messages_session_id_fkey FOREIGN KEY (session_id) REFERENCES bot_sessions(id) ON DELETE CASCADE;

ALTER TABLE ONLY skill_versions
    ADD CONSTRAINT skill_versions_user_id_skill_id_fkey FOREIGN KEY (user_id, skill_id) REFERENCES skills(user_id, id);

ALTER TABLE ONLY skills
    ADD CONSTRAINT skills_recommended_skill_id_fkey FOREIGN KEY (recommended_skill_id) REFERENCES recommended_skills(id) ON DELETE SET NULL;

ALTER TABLE ONLY skills
    ADD CONSTRAINT skills_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY user_notifications
    ADD CONSTRAINT user_notifications_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY worker_commands
    ADD CONSTRAINT worker_commands_worker_fk FOREIGN KEY (user_id, worker_id) REFERENCES workers(user_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY worker_skills
    ADD CONSTRAINT worker_skills_user_id_skill_id_version_fkey FOREIGN KEY (user_id, skill_id, version) REFERENCES skill_versions(user_id, skill_id, version);

ALTER TABLE ONLY worker_skills
    ADD CONSTRAINT worker_skills_user_id_worker_id_fkey FOREIGN KEY (user_id, worker_id) REFERENCES workers(user_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY workers
    ADD CONSTRAINT workers_message_fk FOREIGN KEY (message_id) REFERENCES session_messages(id) ON DELETE SET NULL;

ALTER TABLE ONLY workers
    ADD CONSTRAINT workers_session_fk FOREIGN KEY (session_id) REFERENCES bot_sessions(id) ON DELETE SET NULL;

ALTER TABLE ONLY workers
    ADD CONSTRAINT workers_user_id_bot_id_fkey FOREIGN KEY (user_id, bot_id) REFERENCES bots(user_id, id) ON DELETE CASCADE;

ALTER TABLE ONLY workers
    ADD CONSTRAINT workers_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY workers
    ADD CONSTRAINT workers_user_id_node_id_fkey FOREIGN KEY (user_id, node_id) REFERENCES agent_nodes(user_id, id);

ALTER TABLE ONLY workers
    ADD CONSTRAINT workers_user_id_project_id_fkey FOREIGN KEY (user_id, project_id) REFERENCES projects(user_id, id) ON DELETE CASCADE;

-- Query and partial unique indexes.

CREATE INDEX bot_webhook_admissions_entry ON bot_webhook_admissions USING btree (webhook_id, called_at);
CREATE INDEX bot_webhook_admissions_user ON bot_webhook_admissions USING btree (user_id, called_at);
CREATE INDEX bot_webhook_callback_queue ON bot_webhook_deliveries USING btree (completed_at, id) WHERE (callback_status = 'pending'::text);
CREATE UNIQUE INDEX bot_webhook_delivery_dedup ON bot_webhook_deliveries USING btree (webhook_id, delivery_id) WHERE (delivery_id <> ''::text);
CREATE INDEX bot_webhook_delivery_queue ON bot_webhook_deliveries USING btree (created_at, id) WHERE (status = 'accepted'::text);
CREATE INDEX bot_webhook_delivery_recent ON bot_webhook_deliveries USING btree (webhook_id, created_at DESC);
CREATE INDEX bot_webhook_delivery_session_queue ON bot_webhook_deliveries USING btree (session_id, created_at, id) WHERE (status = 'accepted'::text);
CREATE UNIQUE INDEX one_secretary_per_user ON bots USING btree (user_id) WHERE (kind = 'secretary'::text);
CREATE INDEX personal_chat_recent ON bot_sessions USING btree (user_id, bot_id, last_message_at DESC, id);
CREATE INDEX project_bots_member ON project_bots USING btree (user_id, bot_id);
CREATE INDEX project_group_bots_member ON project_group_bots USING btree (user_id, bot_id);
CREATE INDEX scheduled_tasks_due_idx ON scheduled_tasks USING btree (status, enabled, next_run_at);
CREATE INDEX scheduled_tasks_executor_idx ON scheduled_tasks USING btree (user_id, executor_bot_id);
CREATE INDEX scheduled_tasks_user_idx ON scheduled_tasks USING btree (user_id, updated_at DESC);
CREATE UNIQUE INDEX session_attachment_upload_key ON session_attachments USING btree (user_id, session_id, client_upload_id) WHERE (client_upload_id IS NOT NULL);
CREATE INDEX session_attachments_bot ON session_attachments USING btree (user_id, bot_id);
CREATE INDEX session_attachments_message ON session_attachments USING btree (user_id, message_id);
CREATE INDEX session_attachments_session ON session_attachments USING btree (user_id, session_id);
CREATE UNIQUE INDEX session_message_single_reply ON session_messages USING btree (session_id, reply_to_message_id) WHERE (reply_to_message_id IS NOT NULL);
CREATE INDEX session_messages_chronological ON session_messages USING btree (session_id, created_at, id);
CREATE INDEX session_messages_item_idx ON session_messages USING btree (item_id) WHERE (item_id IS NOT NULL);
CREATE INDEX session_messages_queue_fifo ON session_messages USING btree (session_id, created_at, id) WHERE (status = 'queued');
CREATE INDEX session_messages_turn ON session_messages USING btree (session_id, turn_id) WHERE (turn_id IS NOT NULL);
CREATE UNIQUE INDEX skills_user_recommended_active_uidx ON skills USING btree (user_id, recommended_skill_id) WHERE ((deleted_at IS NULL) AND (recommended_skill_id IS NOT NULL));
CREATE INDEX user_notifications_retry_resource ON user_notifications USING btree (user_id, retry_action, resource_id);
CREATE INDEX user_notifications_status_updated ON user_notifications USING btree (user_id, status, updated_at DESC);
CREATE INDEX worker_commands_pending ON worker_commands USING btree (user_id, node_id, created_at, id) WHERE (delivered_at IS NULL);
CREATE INDEX worker_commands_worker_idx ON worker_commands USING btree (user_id, worker_id);
CREATE INDEX workers_node_status ON workers USING btree (user_id, node_id, status);
CREATE INDEX workers_project_active ON workers (user_id, project_id, created_at DESC, id)
    WHERE project_id IS NOT NULL AND status IN ('queued','running','waiting_user');
CREATE INDEX workers_session_status ON workers USING btree (user_id, session_id, status) WHERE (session_id IS NOT NULL);
CREATE INDEX workspace_change_user_transaction ON workspace_change_log USING btree (user_id, transaction_id);

-- Business invariants and transactionally committed events.

CREATE FUNCTION assign_project_code() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE n bigint; prefix_value text := TG_ARGV[0];
BEGIN
    IF TG_OP='UPDATE' THEN
        IF NEW.code IS DISTINCT FROM OLD.code THEN RAISE EXCEPTION 'project code is immutable' USING ERRCODE='23514'; END IF;
        RETURN NEW;
    END IF;
    INSERT INTO project_code_counters(user_id,prefix,last_number) VALUES(NEW.user_id,prefix_value,1)
      ON CONFLICT(user_id,prefix) DO UPDATE SET last_number=project_code_counters.last_number+1 RETURNING last_number INTO n;
    NEW.code := prefix_value||'-'||lpad(n::text,greatest(3,length(n::text)),'0');
    RETURN NEW;
END $$;

CREATE FUNCTION clear_node_default_worker() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' OR NEW.engine IS DISTINCT FROM OLD.engine OR NOT NEW.enabled THEN
        UPDATE agent_nodes SET default_worker_engine=NULL
        WHERE user_id=OLD.user_id AND id=OLD.node_id AND default_worker_engine=OLD.engine;
    END IF;
    RETURN NULL;
END $$;

CREATE FUNCTION enforce_attachment_session_scope() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.session_id IS NULL OR NEW.bot_id IS NULL OR NOT EXISTS (
        SELECT 1 FROM bot_sessions s WHERE s.id=NEW.session_id AND s.user_id=NEW.user_id AND s.bot_id=NEW.bot_id
    ) THEN
        RAISE EXCEPTION 'attachment session scope required' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END $$;

CREATE FUNCTION enqueue_attachment_event() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    row_data jsonb;
BEGIN
    IF TG_OP = 'DELETE' THEN row_data := to_jsonb(OLD); ELSE row_data := to_jsonb(NEW); END IF;
    INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
    VALUES('attachment.updated',row_data->>'user_id','attachment',row_data->>'id',
        jsonb_build_object('operation',lower(TG_OP),'session_id',row_data->'session_id'));
    RETURN NULL;
END $$;

CREATE FUNCTION enqueue_bot_webhook_event() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
        VALUES('bot.updated',OLD.user_id,'bot',OLD.bot_id,'{}');
    ELSE
        INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
        VALUES('bot.updated',NEW.user_id,'bot',NEW.bot_id,'{}');
    END IF;
    RETURN NULL;
END $$;

CREATE FUNCTION enqueue_connector_webhook() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE event_name text; recipient text; member text; data jsonb;
BEGIN
    IF TG_TABLE_NAME='workers' THEN
        IF NEW.status NOT IN ('succeeded','failed','canceled') THEN RETURN NEW; END IF;
        IF TG_OP='UPDATE' AND OLD.status IN ('succeeded','failed','canceled') THEN RETURN NEW; END IF;
        recipient := NEW.user_id;
        IF NEW.root_origin IN ('external_im','external_webhook') THEN RETURN NEW; END IF;
        member := NEW.bot_id;
        event_name := CASE WHEN NEW.status='failed' THEN 'worker.failed' ELSE 'worker.completed' END;
        data := jsonb_build_object('worker_id',NEW.id,'bot_id',member,'project_id',NEW.project_id,'status',NEW.status);
    ELSE
        IF NEW.kind<>'schedule.failed' OR NEW.status<>'pending' THEN RETURN NEW; END IF;
        IF TG_OP='UPDATE' AND OLD.status='pending' AND OLD.attempts=NEW.attempts THEN RETURN NEW; END IF;
        recipient := NEW.user_id;
        SELECT executor_bot_id INTO member FROM scheduled_tasks WHERE user_id=recipient AND id=NEW.resource_id;
        event_name := 'schedule.failed';
        data := jsonb_build_object('schedule_id',NEW.resource_id,'notification_id',NEW.id,'bot_id',member);
    END IF;
    INSERT INTO connector_webhook_queue(user_id,connector_id,event,payload)
        SELECT c.user_id,c.id,event_name,data || jsonb_build_object('event',event_name,'occurred_at',clock_timestamp())
        FROM connectors c WHERE c.user_id=recipient AND c.bot_id=member AND c.kind='webhook' AND c.enabled
          AND c.config @> '{"outbound_enabled":true}' AND c.config->'events' ? event_name;
    RETURN NEW;
END $$;

CREATE FUNCTION enqueue_group_children_event() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP<>'INSERT' AND OLD.group_id IS NOT NULL THEN
        INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload) VALUES('project_group.updated',OLD.user_id,'project_group',OLD.group_id,'{}');
    END IF;
    IF TG_OP<>'DELETE' AND NEW.group_id IS NOT NULL THEN
        INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload) VALUES('project_group.updated',NEW.user_id,'project_group',NEW.group_id,'{}');
    END IF;
    RETURN NULL;
END $$;

CREATE FUNCTION enqueue_project_member_event() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE r jsonb; resource text; resource_key text; u text;
BEGIN
    IF TG_OP='DELETE' THEN r:=to_jsonb(OLD); ELSE r:=to_jsonb(NEW); END IF;
    u:=r->>'user_id';
    IF TG_TABLE_NAME='project_bots' THEN
        resource:='project'; resource_key:=r->>'project_id';
        INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
        SELECT 'project_group.updated',u,'project_group',group_id,'{}'::jsonb FROM projects WHERE user_id=u AND id=resource_key AND group_id IS NOT NULL;
    ELSE
        resource:='project_group'; resource_key:=r->>'group_id';
    END IF;
    INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload) VALUES
        (resource||'.updated',u,resource,resource_key,'{}'::jsonb),('bot.updated',u,'bot',r->>'bot_id','{}'::jsonb);
    RETURN NULL;
END $$;

CREATE FUNCTION enqueue_schedule_event() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE row_data scheduled_tasks;
BEGIN
    IF TG_OP = 'DELETE' THEN row_data := OLD; ELSE row_data := NEW; END IF;
    IF TG_OP = 'UPDATE' AND NEW IS NOT DISTINCT FROM OLD THEN RETURN NULL; END IF;
    INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
    VALUES ('schedule.updated',row_data.user_id,'schedule',row_data.id,
        jsonb_build_object('operation',lower(TG_OP),'status',row_data.status,'enabled',row_data.enabled));
    RETURN NULL;
END $$;

CREATE FUNCTION enqueue_workspace_event() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    before_row jsonb;
    row_data jsonb;
    event_type text;
    resource text;
    resource_key text;
    recipient text;
    summary jsonb;
    operation text := lower(TG_OP);
BEGIN
    IF TG_OP <> 'INSERT' THEN before_row := to_jsonb(OLD); END IF;
    IF TG_OP = 'DELETE' THEN row_data := before_row; ELSE row_data := to_jsonb(NEW); END IF;
    IF TG_OP = 'UPDATE' THEN
        IF row_data = before_row THEN RETURN NEW; END IF;
        -- Private housekeeping watermarks have no client-visible state.
        IF TG_TABLE_NAME='bots' AND row_data - 'last_memory_upkeep_at' - 'last_memory_upkeep_message_at' =
            before_row - 'last_memory_upkeep_at' - 'last_memory_upkeep_message_at' THEN RETURN NEW; END IF;
        IF TG_TABLE_NAME='bot_sessions' AND row_data - 'memory_seen_seq' - 'profile_seen_seq' = before_row - 'memory_seen_seq' - 'profile_seen_seq' THEN RETURN NEW; END IF;
    END IF;
    recipient := row_data->>'user_id';
    resource_key := row_data->>'id';
    summary := jsonb_build_object('operation', operation);
    CASE TG_TABLE_NAME
      WHEN 'agent_nodes' THEN
        IF TG_OP = 'UPDATE' AND (row_data - 'last_seen' - 'connection_expires_at' #- '{metrics,sampled_at}') = (before_row - 'last_seen' - 'connection_expires_at' #- '{metrics,sampled_at}') THEN RETURN NEW; END IF;
        resource := 'node';
        event_type := CASE TG_OP WHEN 'INSERT' THEN 'node.registered' WHEN 'DELETE' THEN 'node.deleted' ELSE 'node.updated' END;
        summary := summary || jsonb_build_object('online', row_data->'online', 'device_type', row_data->'device_type', 'last_seen', row_data->'last_seen', 'created_at', row_data->'created_at', 'default_worker_engine', row_data->'default_worker_engine', 'alias', row_data->'alias');
      WHEN 'node_agents' THEN
        resource := 'node_agent'; event_type := 'node.agent.updated';
        summary := summary || jsonb_build_object('node_id',row_data->'node_id','engine',row_data->'engine','auth_status',row_data->'auth_status','ready',row_data->'ready','model',row_data->'model','thinking',row_data->'thinking');
      WHEN 'projects' THEN resource := 'project';
      WHEN 'project_nodes' THEN resource := 'project'; event_type := 'project.updated'; resource_key := row_data->>'project_id';
      WHEN 'project_groups' THEN resource := 'project_group';
      WHEN 'bots' THEN
        resource := 'bot';
        IF TG_OP = 'UPDATE' AND row_data->>'deleted_at' IS NOT NULL AND before_row->>'deleted_at' IS NULL THEN event_type := 'bot.deleted'; END IF;
      WHEN 'bot_skills' THEN resource := 'bot'; event_type := 'bot.updated'; resource_key := row_data->>'bot_id';
      WHEN 'bot_sessions' THEN
        resource := 'session'; event_type := 'session.updated';
        summary := summary || jsonb_build_object('bot_id',row_data->'bot_id','status',row_data->'status','has_unread',row_data->'has_unread','unread_count',row_data->'unread_count','needs_you',row_data->'needs_you');
      WHEN 'session_messages' THEN
        resource := 'message'; event_type := 'message.created';
        SELECT user_id INTO recipient FROM bot_sessions WHERE id=row_data->>'session_id';
        summary := summary || jsonb_build_object('session_id',row_data->'session_id','role',row_data->'role');
      WHEN 'workers' THEN
        resource := 'worker'; event_type := 'worker.updated';
        IF TG_OP <> 'UPDATE' OR (NEW.project_id,NEW.status,NEW.task_title,NEW.task_description,NEW.session_id,NEW.updated_at,NEW.started_at)
            IS DISTINCT FROM (OLD.project_id,OLD.status,OLD.task_title,OLD.task_description,OLD.session_id,OLD.updated_at,OLD.started_at) THEN
            INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
                SELECT 'project.updated',recipient,'project',task.project_id,
                    jsonb_build_object('operation','update','worker_id',resource_key)
                FROM (VALUES (row_data->>'project_id',row_data->>'status'),
                             (before_row->>'project_id',before_row->>'status')) AS task(project_id,status)
                WHERE task.project_id IS NOT NULL AND task.status IN ('queued','running','waiting_user')
                GROUP BY task.project_id;
        END IF;
      WHEN 'items' THEN
        resource := 'item'; event_type := 'item.updated';
        IF (TG_OP = 'INSERT' AND row_data->>'question_card' IS NOT NULL)
           OR (TG_OP = 'UPDATE' AND (row_data->'question_card' IS DISTINCT FROM before_row->'question_card' OR (row_data->>'question_card' IS NOT NULL AND row_data->'status' IS DISTINCT FROM before_row->'status'))) THEN
            INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
            VALUES('question.updated',recipient,'item',resource_key,summary);
        END IF;
      WHEN 'skills' THEN resource := 'skill'; event_type := 'skill.updated';
      WHEN 'skill_versions' THEN resource := 'skill'; event_type := 'skill.updated'; resource_key := row_data->>'skill_id';
      WHEN 'connectors' THEN resource := 'connector'; event_type := 'connector.updated';
      ELSE RAISE EXCEPTION 'unknown event source %', TG_TABLE_NAME;
    END CASE;
    -- Card labels follow the live session and device names. A member rename
    -- already refreshes projects through the ordinary bot change projection.
    IF TG_OP = 'UPDATE' AND (
            (TG_TABLE_NAME='agent_nodes' AND (row_data->'name' IS DISTINCT FROM before_row->'name'
                OR row_data->'alias' IS DISTINCT FROM before_row->'alias')) OR
            (TG_TABLE_NAME='bot_sessions' AND row_data->'title' IS DISTINCT FROM before_row->'title')) THEN
        INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
            SELECT DISTINCT 'project.updated',recipient,'project',w.project_id,jsonb_build_object('operation','update')
            FROM workers w WHERE w.user_id=recipient AND w.project_id IS NOT NULL
              AND w.status IN ('queued','running','waiting_user')
              AND ((TG_TABLE_NAME='agent_nodes' AND w.node_id=resource_key)
                   OR (TG_TABLE_NAME='bot_sessions' AND w.session_id=resource_key));
    END IF;
    IF event_type IS NULL THEN event_type := resource || CASE TG_OP WHEN 'INSERT' THEN '.created' WHEN 'DELETE' THEN '.deleted' ELSE '.updated' END; END IF;
    IF recipient IS NOT NULL THEN
        INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
        VALUES(event_type,recipient,resource,resource_key,summary);
    END IF;
    RETURN NULL;
END $$;

CREATE FUNCTION filter_workspace_event() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    -- Multiple writes can invalidate the same projection within a transaction.
    -- Never fold individual questions, notifications or broad project changes.
    IF (NEW.type='task.updated'
        OR (NEW.type IN ('message.created','worker.updated') AND NEW.payload->>'operation'='update')
        OR (NEW.type='project.updated' AND NEW.payload->>'task_projection'='true'))
        AND EXISTS (SELECT FROM workspace_change_log
            WHERE user_id=NEW.user_id AND transaction_id=pg_current_xact_id()
              AND type=NEW.type AND resource_id=NEW.resource_id) THEN
        RETURN NULL;
    END IF;
    IF NEW.resource_type='skill' AND EXISTS (SELECT 1 FROM skills s WHERE s.id=NEW.resource_id AND s.user_id=NEW.user_id AND s.builtin AND NOT s.builtin_mountable) THEN
        RETURN NULL;
    END IF;
    RETURN NEW;
END $$;

CREATE FUNCTION prevent_skill_version_mutation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN RAISE EXCEPTION 'skill versions are immutable'; END $$;

CREATE FUNCTION refresh_scheduled_bot_names() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE scheduled_tasks SET creator_bot_name=NEW.name, updated_at=now()
        WHERE user_id=NEW.user_id AND creator_bot_id=NEW.id AND creator_bot_name<>NEW.name;
    UPDATE scheduled_tasks SET executor_bot_name=NEW.name, updated_at=now()
        WHERE user_id=NEW.user_id AND executor_bot_id=NEW.id AND executor_bot_name<>NEW.name;
    RETURN NULL;
END $$;

CREATE FUNCTION remove_deleted_bot_connectors() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM connectors WHERE user_id=NEW.user_id AND bot_id=NEW.id;
    RETURN NEW;
END $$;

-- Project projection invalidations do not require unrelated member/group data.
CREATE FUNCTION retain_workspace_change() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.type <> 'toast' AND NEW.resource_type <> 'transfer' THEN
        INSERT INTO workspace_change_log(event_id,user_id,transaction_id,type,resource_type,resource_id,session_id)
        VALUES(NEW.event_id,NEW.user_id,pg_current_xact_id(),NEW.type,
            CASE WHEN NEW.type='project.updated' AND NEW.payload->>'task_projection'='true' THEN 'task_projection' ELSE NEW.resource_type END,
            NEW.resource_id,NEW.payload->>'session_id');
    END IF;
    RETURN NULL;
END $$;

CREATE FUNCTION skiff_session_pending(session_key text) RETURNS boolean LANGUAGE sql STABLE AS $$
 -- A sender may show the existing link to the receiving conversation, but a
 -- waiting collaboration by itself is not a second decision or push intent.
 WITH RECURSIVE scope(user_id,session_id,order_id) AS (
    SELECT user_id,id,NULL::text FROM bot_sessions WHERE id=session_key
    UNION
    SELECT c.user_id,c.target_session_id,c.id FROM scope s JOIN task_cards c
    ON (c.user_id,c.origin_session_id)=(s.user_id,s.session_id)
    WHERE c.need_callback AND c.to_kind='pai' AND c.status IN ('pending','running') AND (s.order_id IS NULL OR c.parent_id=s.order_id)
 )
 SELECT EXISTS (
    SELECT FROM scope s JOIN decisions d ON (d.user_id,d.session_id)=(s.user_id,s.session_id)
    JOIN bot_sessions b ON b.id=d.session_id
    WHERE d.status='pending' AND (d.expires_at IS NULL OR d.expires_at>now())
    AND (s.order_id IS NULL OR b.collaboration_id=s.order_id OR EXISTS(SELECT FROM task_cards dc WHERE dc.user_id=d.user_id AND dc.id=d.id AND dc.parent_id=s.order_id) OR EXISTS(
        SELECT FROM workers w WHERE w.user_id=d.user_id AND w.id=d.target_id AND w.collaboration_id=s.order_id))
 );
$$;

CREATE FUNCTION skiff_worker_started_at() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.started_at IS NULL AND NEW.status IN ('running','waiting_user') THEN
        NEW.started_at := NEW.updated_at;
    END IF;
    RETURN NEW;
END $$;

CREATE FUNCTION touch_project_member_relation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.relation_description IS DISTINCT FROM OLD.relation_description THEN NEW.updated_at:=clock_timestamp(); END IF;
    RETURN NEW;
END $$;

CREATE FUNCTION lock_new_chat_defaults() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.chat_engine IS NULL THEN
        SELECT chat_engine,chat_model,chat_thinking INTO NEW.chat_engine,NEW.chat_model,NEW.chat_thinking
        FROM bots WHERE (user_id,id)=(NEW.user_id,NEW.bot_id);
    END IF;
    RETURN NEW;
END $$;

CREATE TRIGGER lock_new_chat_defaults BEFORE INSERT ON bot_sessions FOR EACH ROW EXECUTE FUNCTION lock_new_chat_defaults();

CREATE FUNCTION enqueue_worker_workspace_cleanup() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='DELETE' THEN
        IF OLD.node_id='cloud' AND EXISTS (SELECT 1 FROM users WHERE id=OLD.user_id) THEN
            INSERT INTO worker_workspace_cleanups VALUES(OLD.user_id,OLD.id,true)
            ON CONFLICT(user_id,worker_id) DO UPDATE SET remove_workspace=true;
        END IF;
    ELSIF NEW.node_id='cloud' AND NEW.status IN ('succeeded','failed','canceled') THEN
        INSERT INTO worker_workspace_cleanups VALUES(NEW.user_id,NEW.id,false) ON CONFLICT DO NOTHING;
    END IF;
    RETURN NULL;
END $$;
CREATE TRIGGER worker_workspace_cleanup AFTER INSERT OR DELETE OR UPDATE OF status ON workers
FOR EACH ROW EXECUTE FUNCTION enqueue_worker_workspace_cleanup();

-- Triggers.

CREATE TRIGGER attachment_session_scope BEFORE INSERT OR UPDATE OF user_id, session_id, bot_id ON session_attachments FOR EACH ROW EXECUTE FUNCTION enforce_attachment_session_scope();
CREATE TRIGGER bot_webhook_delivery_event AFTER INSERT OR UPDATE ON bot_webhook_deliveries FOR EACH ROW EXECUTE FUNCTION enqueue_bot_webhook_event();
CREATE TRIGGER bot_webhook_event AFTER INSERT OR DELETE OR UPDATE ON connectors FOR EACH ROW EXECUTE FUNCTION enqueue_bot_webhook_event();
CREATE TRIGGER clear_node_default_worker AFTER DELETE OR UPDATE OF engine, enabled ON node_agents FOR EACH ROW EXECUTE FUNCTION clear_node_default_worker();
CREATE TRIGGER connector_schedule_webhook AFTER INSERT OR UPDATE ON user_notifications FOR EACH ROW EXECUTE FUNCTION enqueue_connector_webhook();
CREATE TRIGGER connector_worker_webhook AFTER INSERT OR UPDATE OF status ON workers FOR EACH ROW EXECUTE FUNCTION enqueue_connector_webhook();
CREATE TRIGGER group_children_event AFTER INSERT OR DELETE OR UPDATE OF group_id ON projects FOR EACH ROW EXECUTE FUNCTION enqueue_group_children_event();
CREATE TRIGGER group_member_event AFTER INSERT OR DELETE ON project_group_bots FOR EACH ROW EXECUTE FUNCTION enqueue_project_member_event();
CREATE TRIGGER filter_workspace_event BEFORE INSERT ON event_outbox FOR EACH ROW EXECUTE FUNCTION filter_workspace_event();
CREATE TRIGGER immutable_group_code BEFORE INSERT OR UPDATE ON project_groups FOR EACH ROW EXECUTE FUNCTION assign_project_code('PG');
CREATE TRIGGER immutable_project_code BEFORE INSERT OR UPDATE ON projects FOR EACH ROW EXECUTE FUNCTION assign_project_code('P');
CREATE TRIGGER immutable_skill_version BEFORE UPDATE ON skill_versions FOR EACH ROW EXECUTE FUNCTION prevent_skill_version_mutation();

CREATE TRIGGER project_member_event AFTER INSERT OR DELETE ON project_bots FOR EACH ROW EXECUTE FUNCTION enqueue_project_member_event();
CREATE TRIGGER relation_touch BEFORE UPDATE OF relation_description ON project_bots FOR EACH ROW EXECUTE FUNCTION touch_project_member_relation();
CREATE TRIGGER relation_touch BEFORE UPDATE OF relation_description ON project_group_bots FOR EACH ROW EXECUTE FUNCTION touch_project_member_relation();
CREATE TRIGGER relation_updated AFTER UPDATE OF relation_description ON project_bots FOR EACH ROW WHEN ((new.relation_description IS DISTINCT FROM old.relation_description)) EXECUTE FUNCTION enqueue_project_member_event();
CREATE TRIGGER relation_updated AFTER UPDATE OF relation_description ON project_group_bots FOR EACH ROW WHEN ((new.relation_description IS DISTINCT FROM old.relation_description)) EXECUTE FUNCTION enqueue_project_member_event();
CREATE TRIGGER remove_deleted_bot_connectors AFTER UPDATE OF deleted_at ON bots FOR EACH ROW WHEN (NEW.deleted_at IS NOT NULL AND OLD.deleted_at IS NULL) EXECUTE FUNCTION remove_deleted_bot_connectors();
CREATE TRIGGER retain_workspace_change AFTER INSERT ON event_outbox FOR EACH ROW EXECUTE FUNCTION retain_workspace_change();
CREATE TRIGGER scheduled_bot_names AFTER UPDATE OF name ON bots FOR EACH ROW WHEN ((old.name IS DISTINCT FROM new.name)) EXECUTE FUNCTION refresh_scheduled_bot_names();
CREATE TRIGGER scheduled_task_event AFTER INSERT OR DELETE OR UPDATE ON scheduled_tasks FOR EACH ROW EXECUTE FUNCTION enqueue_schedule_event();
CREATE TRIGGER worker_started_at BEFORE INSERT OR UPDATE OF status ON workers FOR EACH ROW EXECUTE FUNCTION skiff_worker_started_at();

CREATE TRIGGER workspace_attachment_event AFTER INSERT OR DELETE OR UPDATE ON session_attachments FOR EACH ROW EXECUTE FUNCTION enqueue_attachment_event();
CREATE TRIGGER workspace_event AFTER INSERT OR DELETE OR UPDATE ON agent_nodes FOR EACH ROW EXECUTE FUNCTION enqueue_workspace_event();
CREATE TRIGGER workspace_event AFTER INSERT OR DELETE OR UPDATE ON bot_sessions FOR EACH ROW EXECUTE FUNCTION enqueue_workspace_event();
CREATE TRIGGER workspace_event AFTER INSERT OR DELETE OR UPDATE ON bot_skills FOR EACH ROW EXECUTE FUNCTION enqueue_workspace_event();
CREATE TRIGGER workspace_event AFTER INSERT OR DELETE OR UPDATE ON bots FOR EACH ROW EXECUTE FUNCTION enqueue_workspace_event();
CREATE TRIGGER workspace_event AFTER INSERT OR DELETE OR UPDATE ON connectors FOR EACH ROW EXECUTE FUNCTION enqueue_workspace_event();
CREATE TRIGGER workspace_event AFTER INSERT OR DELETE OR UPDATE ON items FOR EACH ROW EXECUTE FUNCTION enqueue_workspace_event();
CREATE TRIGGER workspace_event AFTER INSERT OR DELETE OR UPDATE ON node_agents FOR EACH ROW EXECUTE FUNCTION enqueue_workspace_event();
CREATE TRIGGER workspace_event AFTER INSERT OR DELETE OR UPDATE ON project_groups FOR EACH ROW EXECUTE FUNCTION enqueue_workspace_event();
CREATE TRIGGER workspace_event AFTER INSERT OR DELETE OR UPDATE ON project_nodes FOR EACH ROW EXECUTE FUNCTION enqueue_workspace_event();
CREATE TRIGGER workspace_event AFTER INSERT OR DELETE OR UPDATE ON projects FOR EACH ROW EXECUTE FUNCTION enqueue_workspace_event();
CREATE TRIGGER workspace_event AFTER INSERT OR DELETE OR UPDATE ON skill_versions FOR EACH ROW EXECUTE FUNCTION enqueue_workspace_event();
CREATE TRIGGER workspace_event AFTER INSERT OR DELETE OR UPDATE ON skills FOR EACH ROW EXECUTE FUNCTION enqueue_workspace_event();
CREATE TRIGGER workspace_event AFTER INSERT OR DELETE OR UPDATE ON workers FOR EACH ROW EXECUTE FUNCTION enqueue_workspace_event();
CREATE TRIGGER workspace_message_event AFTER INSERT OR DELETE OR UPDATE ON session_messages FOR EACH ROW EXECUTE FUNCTION enqueue_workspace_event();

-- Fixed platform and workspace synchronization seed rows.

INSERT INTO platform_cloud_agents(engine, enabled)
VALUES ('codex', false), ('claude', false), ('agy', false), ('zcode', false),
       ('gemini', false), ('copilot', false), ('cursor', false), ('kimi', false);

INSERT INTO workspace_sync_meta(singleton) VALUES (true);

CREATE TABLE cloud_storage_reports (
    user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    source text NOT NULL CHECK (source IN ('bot','worker')),
    revision bigint NOT NULL CHECK (revision > 0),
    file_bytes bigint NOT NULL CHECK (file_bytes >= 0),
    PRIMARY KEY (user_id, source)
);

CREATE UNIQUE INDEX connector_inbound_id ON connectors(id) WHERE public_id IS NOT NULL;
CREATE UNIQUE INDEX connector_provider_account ON connectors(kind,app_id) WHERE enabled AND kind IN ('feishu','wechat') AND app_id<>'';
CREATE VIEW bot_webhooks AS
SELECT id,user_id,bot_id,public_id,name,config->>'adapter' AS adapter,'analyze_only'::text AS permission,
       config @> '{"legacy_inbound_token":true}' AS legacy_inbound_token,
       config->>'session_mode' AS session_mode,(config->>'rate_limit_per_hour')::integer AS rate_limit_per_hour,
       CASE WHEN enabled AND config @> '{"outbound_enabled":true,"reply_callback":true}'
            THEN config->>'target_url' ELSE '' END AS callback_url,
       enabled AND config @> '{"inbound_enabled":true}' AS enabled,
       inbound_secret_ciphertext AS secret_ciphertext,inbound_secret_hint AS secret_hint,
       default_session_id,last_called_at,last_signature_valid,last_status,last_session_id,last_delivery_id,total_calls,created_at,updated_at,trust_mode,policy_revision
FROM connectors WHERE kind='webhook' AND public_id IS NOT NULL;

ALTER TABLE bot_sessions ADD FOREIGN KEY (user_id,bot_id,connector_id) REFERENCES connectors(user_id,bot_id,id) ON DELETE SET NULL (connector_id);

CREATE TABLE connector_conversations (
    user_id text NOT NULL,
    bot_id text NOT NULL,
    connector_id text NOT NULL,
    external_chat_id text NOT NULL,
    chat_type text NOT NULL CHECK (chat_type IN ('p2p','group')),
    session_id text NOT NULL UNIQUE,
    last_activity_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (user_id,connector_id,external_chat_id),
    FOREIGN KEY (user_id,bot_id,connector_id) REFERENCES connectors(user_id,bot_id,id) ON DELETE CASCADE,
    FOREIGN KEY (user_id,bot_id,session_id) REFERENCES bot_sessions(user_id,bot_id,id) ON DELETE CASCADE
);

CREATE TABLE connector_inbox (
    seq bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id text NOT NULL,
    connector_id text NOT NULL,
    bot_id text NOT NULL,
    session_id text,
    external_chat_id text NOT NULL,
    external_message_id text NOT NULL,
    reply_id text NOT NULL,
    sender_id text NOT NULL,
    source_app_id text NOT NULL,
    sent_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    body text NOT NULL,
    state text NOT NULL CHECK (state IN ('queued','running','merged','reply','sending','done','waiting','failed','revoked')),
    turn_id text,
    reply_text text NOT NULL DEFAULT '',
    attempts integer NOT NULL DEFAULT 0,
    available_at timestamptz NOT NULL DEFAULT now(),
    received_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    admission_id text,
    request_digest text NOT NULL DEFAULT '',
    chat_type text NOT NULL DEFAULT '',
    binding_digest text,
    policy_revision bigint,
    FOREIGN KEY(user_id,admission_id) REFERENCES admissions(user_id,id) ON DELETE SET NULL (admission_id),
    UNIQUE (user_id,connector_id,external_message_id),
    FOREIGN KEY (user_id,bot_id,connector_id) REFERENCES connectors(user_id,bot_id,id) ON DELETE CASCADE,
    FOREIGN KEY (user_id,bot_id,session_id) REFERENCES bot_sessions(user_id,bot_id,id) ON DELETE SET NULL (session_id)
);
CREATE FUNCTION connector_policy_change() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.policy_revision := OLD.policy_revision;
    IF (NEW.bot_id,NEW.app_id,NEW.enabled,NEW.trust_mode,NEW.bound_sender,NEW.bound_chat,NEW.config,NEW.public_id,
        NEW.secret_ciphertext,NEW.inbound_secret_ciphertext,NEW.callback_secret_ciphertext) IS DISTINCT FROM
       (OLD.bot_id,OLD.app_id,OLD.enabled,OLD.trust_mode,OLD.bound_sender,OLD.bound_chat,OLD.config,OLD.public_id,
        OLD.secret_ciphertext,OLD.inbound_secret_ciphertext,OLD.callback_secret_ciphertext) THEN
        NEW.policy_revision := OLD.policy_revision+1;
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER connector_policy BEFORE UPDATE ON connectors FOR EACH ROW EXECUTE FUNCTION connector_policy_change();

-- A source is still bound only while BOTH the private request and original
-- thread exist. A new credential, recipient, callback or trust never retargets it.
CREATE VIEW bound_ingress AS
SELECT a.*,c.policy_revision
FROM admissions a JOIN connectors c ON (c.user_id,c.bot_id,c.id)=(a.user_id,a.bot_id,a.actor)
JOIN items i ON (i.user_id,i.id,i.epoch)=(a.user_id,a.task_id,a.task_epoch)
JOIN bot_sessions s ON (s.user_id,s.bot_id,s.id)=(a.user_id,a.bot_id,a.session_id)
JOIN bot_sessions orig ON (orig.user_id,orig.bot_id,orig.id)=(a.user_id,a.bot_id,a.scope_json->>'thread')
JOIN users u ON u.id=a.user_id
JOIN bots b ON (b.user_id,b.id)=(a.user_id,a.bot_id)
WHERE a.policy_version=2 AND a.parent_admission_id IS NULL AND a.revoked_at IS NULL
AND a.expires_at>clock_timestamp() AND (i.status<>'canceled' OR a.finalized_at IS NOT NULL)
AND s.deleting_at IS NULL AND s.closed_at IS NULL AND orig.deleting_at IS NULL AND orig.closed_at IS NULL
AND u.deleted_at IS NULL AND b.deleted_at IS NULL AND b.deleting_at IS NULL
AND c.enabled AND c.policy_revision::text=a.scope_json->>'revision'
AND ((a.channel='webhook' AND c.config @> '{"inbound_enabled":true}' AND EXISTS (
 SELECT FROM bot_webhook_deliveries d WHERE (d.user_id,d.webhook_id,d.id,d.admission_id,d.session_id)=(a.user_id,c.id,a.source_id,a.id,orig.id)
 AND d.signature_valid AND NOT d.is_sample AND d.request_digest=a.scope_json->>'request'
 AND encode(sha256(convert_to(jsonb_build_array(d.delivery_id,d.event_key,c.id,c.policy_revision)::text,'UTF8')),'hex')=a.scope_json->>'target'))
 OR (a.channel='im' AND EXISTS (
 SELECT FROM connector_inbox m JOIN connector_conversations v ON v.session_id=m.session_id
 WHERE (m.user_id,m.connector_id,m.seq::text,m.admission_id,m.session_id,m.source_app_id)=(a.user_id,c.id,a.source_id,a.id,orig.id,c.app_id)
 AND m.request_digest=a.scope_json->>'request' AND v.chat_type=m.chat_type AND v.external_chat_id=m.external_chat_id
 AND v.last_activity_at>clock_timestamp()-interval '12 hours'
 AND encode(sha256(convert_to(jsonb_build_array(m.source_app_id,m.external_chat_id,m.chat_type,m.sender_id,m.reply_id,c.policy_revision)::text,'UTF8')),'hex')=a.scope_json->>'target')));

CREATE VIEW live_ingress AS
SELECT g.id AS grant_id,r.id AS root_id,r.user_id,r.bot_id,r.session_id,r.task_id,r.task_epoch,r.origin,r.scope_json->>'mode' AS mode
FROM bound_ingress r JOIN admissions g ON g.user_id=r.user_id AND (g.id=r.id OR g.parent_admission_id=r.id)
WHERE g.status='active' AND g.revoked_at IS NULL AND g.finalized_at IS NULL AND g.expires_at>clock_timestamp()
 AND g.scope_json=r.scope_json AND (g.id=r.id OR (r.status='approved' AND EXISTS(
   SELECT FROM decisions d WHERE d.user_id=r.user_id AND d.id=r.decision_id AND d.status='accepted' AND d.result_ref=g.id
     AND d.payload_json->'proposal'=g.scope_json)));

CREATE INDEX connector_inbox_rate ON connector_inbox(user_id,connector_id,received_at);
CREATE INDEX connector_inbox_ready ON connector_inbox(seq) WHERE state='queued';
CREATE INDEX connector_inbox_session ON connector_inbox(session_id,seq) WHERE state='queued';
CREATE INDEX connector_inbox_delivery ON connector_inbox(user_id,connector_id,external_chat_id,seq) WHERE state IN ('reply','sending','queued','running');

-- Native model turns retain the engine and directory generation admitted with
-- their lease, even when the conversation changes its next-turn configuration.

CREATE FUNCTION snapshot_chat_turn_engine() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' OR NEW.active_turn_id IS DISTINCT FROM OLD.active_turn_id THEN
        IF NEW.active_turn_id IS NULL THEN
            NEW.active_turn_engine := NULL;
            NEW.active_turn_generation := NULL;
        ELSE
            NEW.active_turn_engine := nullif(NEW.chat_engine, '');
            NEW.active_turn_generation := NEW.engine_generation;
            IF NEW.engine_handoff IS NOT NULL THEN
                NEW.engine_handoff := NEW.engine_handoff || '{"started":true}'::jsonb;
            END IF;
        END IF;
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER snapshot_chat_turn_engine BEFORE INSERT OR UPDATE OF active_turn_id ON bot_sessions
    FOR EACH ROW EXECUTE FUNCTION snapshot_chat_turn_engine();

CREATE TABLE bot_memory_events (
    id bigserial PRIMARY KEY,
    user_id text NOT NULL,
    bot_id text NOT NULL,
    source_session_id text,
    action text NOT NULL CHECK (action IN ('remember','forget','replace','topic_update','topic_delete','upkeep')),
    change_refs jsonb, -- NULL requires a fresh page; otherwise only line ranges, never content.
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    FOREIGN KEY (user_id,bot_id) REFERENCES bots(user_id,id) ON DELETE CASCADE
);
CREATE INDEX bot_memory_events_member ON bot_memory_events(user_id,bot_id,id);

-- A bounded lease fences both concurrent schedulers and late tool callbacks.
CREATE TABLE bot_memory_upkeep_leases (
    user_id text NOT NULL,
    bot_id text NOT NULL,
    turn_id text NOT NULL,
    expires_at timestamptz NOT NULL,
    PRIMARY KEY (user_id,bot_id),
    FOREIGN KEY (user_id,bot_id) REFERENCES bots(user_id,id) ON DELETE CASCADE
);

CREATE FUNCTION advance_bot_profile_seq() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF (NEW.name,NEW.summary) IS DISTINCT FROM (OLD.name,OLD.summary) THEN
        NEW.profile_seq := OLD.profile_seq+1;
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER advance_bot_profile_seq BEFORE UPDATE OF name,summary ON bots
    FOR EACH ROW EXECUTE FUNCTION advance_bot_profile_seq();
CREATE FUNCTION initialize_profile_seen_seq() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    SELECT profile_seq INTO NEW.profile_seen_seq FROM bots WHERE user_id=NEW.user_id AND id=NEW.bot_id;
    RETURN NEW;
END $$;
CREATE TRIGGER initialize_profile_seen_seq BEFORE INSERT ON bot_sessions
    FOR EACH ROW EXECUTE FUNCTION initialize_profile_seen_seq();

-- Durable project tasks and their live activities.
CREATE SEQUENCE task_number AS bigint;
CREATE FUNCTION assign_task_code() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE n text;
BEGIN
    IF TG_OP='INSERT' THEN
        n := nextval('task_number')::text;
        NEW.code := 'T-'||lpad(n,greatest(3,length(n)),'0');
    ELSIF NEW.code IS DISTINCT FROM OLD.code THEN
        RAISE EXCEPTION 'task code is immutable' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER immutable_task_code BEFORE INSERT OR UPDATE ON items FOR EACH ROW EXECUTE FUNCTION assign_task_code();
CREATE INDEX items_project_status ON items(user_id,project_id,status,updated_at DESC);
CREATE INDEX items_session_status ON items(user_id,session_id,status);
CREATE INDEX items_bot_status ON items(user_id,bot_id,status);

CREATE INDEX workers_task ON workers(user_id,task_id,updated_at DESC);

CREATE FUNCTION protect_decision() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF (NEW.user_id,NEW.id,NEW.task_id,NEW.task_epoch,NEW.session_id,NEW.turn_id,NEW.kind,
        NEW.target_kind,NEW.target_id,NEW.intent_key,NEW.target_digest,NEW.payload_json,NEW.expires_at)
       IS DISTINCT FROM
       (OLD.user_id,OLD.id,OLD.task_id,OLD.task_epoch,OLD.session_id,OLD.turn_id,OLD.kind,
        OLD.target_kind,OLD.target_id,OLD.intent_key,OLD.target_digest,OLD.payload_json,OLD.expires_at)
       OR (OLD.result_ref IS NOT NULL AND NEW.result_ref IS DISTINCT FROM OLD.result_ref)
       OR (NEW.status<>OLD.status AND (OLD.status<>'pending' OR NEW.revision<>OLD.revision+1))
       OR (NEW.status=OLD.status AND NEW.revision<>OLD.revision) THEN
        RAISE EXCEPTION 'immutable decision or invalid transition' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER immutable_decision BEFORE UPDATE ON decisions FOR EACH ROW EXECUTE FUNCTION protect_decision();

CREATE FUNCTION skiff_task_timestamps() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='UPDATE' THEN
        NEW.updated_at := clock_timestamp();
        NEW.last_activity_at := NEW.updated_at;
        NEW.version := OLD.version;
        IF (NEW.title,NEW.description,NEW.done_means,NEW.status,NEW.project_id,NEW.bot_id,NEW.session_id,
            NEW.epoch,NEW.completion_note,NEW.cancel_reason,NEW.decision)
            IS DISTINCT FROM
           (OLD.title,OLD.description,OLD.done_means,OLD.status,OLD.project_id,OLD.bot_id,OLD.session_id,
            OLD.epoch,OLD.completion_note,OLD.cancel_reason,OLD.decision) THEN
            NEW.version := OLD.version+1;
        END IF;
        IF (OLD.status IN ('done','canceled') AND NEW.status NOT IN ('done','canceled')) IS DISTINCT FROM
           (NEW.epoch=OLD.epoch+1) OR NEW.epoch NOT IN (OLD.epoch,OLD.epoch+1) THEN
            RAISE EXCEPTION 'invalid task generation' USING ERRCODE='23514';
        END IF;
    END IF;
    IF NEW.status IN ('done','canceled') THEN
        NEW.closed_at := coalesce(NEW.closed_at,clock_timestamp());
    ELSE NEW.closed_at := NULL; END IF;
    RETURN NEW;
END $$;

CREATE FUNCTION record_task_event() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    event text;
    parent text;
    generation bigint;
    ref text;
    actor text;
    activity text;
BEGIN
    IF TG_TABLE_NAME='items' THEN
        IF TG_OP='UPDATE' AND NEW.version=OLD.version AND NEW.summary=OLD.summary THEN RETURN NEW; END IF;
        event := CASE WHEN TG_OP='INSERT' THEN 'task.created' WHEN NEW.epoch<>OLD.epoch THEN 'task.reopened'
                 WHEN NEW.status<>OLD.status THEN 'task.'||NEW.status ELSE 'task.updated' END;
        parent := NEW.id;
        generation := NEW.epoch;
        actor := coalesce(nullif(current_setting('paico.task_actor',true),''),'system');
    ELSE
        IF NEW.task_id IS NULL OR (TG_OP='UPDATE' AND OLD.status=NEW.status) THEN RETURN NEW; END IF;
        parent := NEW.task_id;
        ref := NEW.id;
        IF TG_TABLE_NAME='task_cards' THEN
            IF NEW.to_kind<>'pai' THEN RETURN NEW; END IF;
            activity:=CASE WHEN NEW.kind='receipt' THEN 'receipt' WHEN NEW.schedule_id IS NOT NULL THEN 'schedule' ELSE 'collaboration' END;
        ELSE
            activity:=CASE WHEN TG_TABLE_NAME='decisions' THEN 'decision' ELSE 'device_run' END;
        END IF;
        event := activity||'.'||NEW.status;
        -- Serialize allocation before taking a sequence value, including progress-only updates.
        UPDATE items SET last_activity_at=clock_timestamp() WHERE user_id=NEW.user_id AND id=parent RETURNING epoch INTO generation;
        IF NOT FOUND THEN RETURN NEW; END IF;
        generation := coalesce(NEW.task_epoch,generation);
        actor := 'system';
        IF TG_TABLE_NAME='decisions' THEN
            IF NEW.decided_by IS NOT NULL THEN actor := NEW.decided_by; END IF;
        END IF;
    END IF;
    INSERT INTO task_events(user_id,task_id,epoch,activity_id,activity_type,actor_kind,actor_id,event_type,summary,evidence_ref)
    VALUES(NEW.user_id,parent,generation,ref,activity,split_part(actor,':',1),split_part(actor,':',2),event,NEW.status,coalesce(ref,parent));
    RETURN NEW;
END $$;
CREATE TRIGGER task_history AFTER INSERT OR UPDATE ON items FOR EACH ROW EXECUTE FUNCTION record_task_event();
CREATE TRIGGER task_history AFTER INSERT OR UPDATE OF status ON workers FOR EACH ROW EXECUTE FUNCTION record_task_event();
CREATE TRIGGER task_history AFTER INSERT OR UPDATE OF status ON task_cards FOR EACH ROW EXECUTE FUNCTION record_task_event();
CREATE TRIGGER task_history AFTER INSERT OR UPDATE OF status ON decisions FOR EACH ROW EXECUTE FUNCTION record_task_event();

CREATE FUNCTION bind_task_epoch() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.task_id IS NOT NULL THEN
        SELECT epoch INTO NEW.task_epoch FROM items WHERE user_id=NEW.user_id AND id=NEW.task_id FOR UPDATE;
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER task_generation BEFORE INSERT OR UPDATE OF task_id ON workers FOR EACH ROW EXECUTE FUNCTION bind_task_epoch();
CREATE TRIGGER task_timestamps BEFORE INSERT OR UPDATE ON items
    FOR EACH ROW EXECUTE FUNCTION skiff_task_timestamps();

-- Keep project deltas and SSE in sync with the durable task projection.
-- Push notifications still originate from messages, decisions and activity results.
CREATE FUNCTION skiff_task_projection_event() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    before_row jsonb;
    row_data jsonb;
    recipient text;
    resource_key text;
BEGIN
    IF TG_OP <> 'INSERT' THEN before_row := to_jsonb(OLD); END IF;
    IF TG_OP = 'DELETE' THEN row_data := before_row; ELSE row_data := to_jsonb(NEW); END IF;
    IF TG_OP = 'UPDATE' AND row_data = before_row THEN RETURN NULL; END IF;
    recipient := row_data->>'user_id';
    resource_key := row_data->>'id';
    IF TG_TABLE_NAME='items' THEN
        INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
        VALUES('task.updated',recipient,'task',resource_key,jsonb_build_object('operation',lower(TG_OP),'code',row_data->>'code'));
    ELSIF TG_TABLE_NAME='bot_sessions' THEN
        IF TG_OP='UPDATE' AND (row_data->'needs_you',row_data->'title') IS NOT DISTINCT FROM
            (before_row->'needs_you',before_row->'title') THEN RETURN NULL; END IF;
        INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
            SELECT DISTINCT 'project.updated',recipient,'project',i.project_id,jsonb_build_object('operation','update','task_projection',true)
            FROM items i WHERE i.user_id=recipient AND i.session_id=resource_key AND i.project_id IS NOT NULL;
        RETURN NULL;
    ELSIF TG_TABLE_NAME='agent_nodes' THEN
        IF TG_OP <> 'UPDATE' OR (row_data->'name',row_data->'alias') IS NOT DISTINCT FROM
            (before_row->'name',before_row->'alias') THEN RETURN NULL; END IF;
        INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
            SELECT DISTINCT 'task.updated',recipient,'task',i.id,jsonb_build_object('operation','update','task_projection',true,'code',i.code)
            FROM workers w JOIN items i ON (i.user_id,i.id)=(w.user_id,w.task_id)
            WHERE w.user_id=recipient AND w.node_id=resource_key;
        RETURN NULL;
    ELSE
        IF TG_TABLE_NAME='task_cards' AND row_data->>'kind'='request' AND row_data->>'from_kind'='pai' AND row_data->>'to_kind'='pai' THEN
            INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
            VALUES('collaboration.updated',recipient,'collaboration',resource_key,jsonb_build_object(
                'operation',lower(TG_OP),'session_id',row_data->>'origin_session_id','expect_reply',row_data->'need_callback'));
        END IF;
        -- Activity events follow the task's current project, not its original execution scope.
        IF row_data->>'task_id' IS NOT NULL OR before_row->>'task_id' IS NOT NULL THEN
            INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
            SELECT 'task.updated',recipient,'task',i.id,jsonb_build_object('operation','update','task_projection',true,'code',i.code)
            FROM items i WHERE i.user_id=recipient AND i.id IN (row_data->>'task_id',before_row->>'task_id');
            INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
            SELECT DISTINCT 'project.updated',recipient,'project',i.project_id,jsonb_build_object('operation','update','task_projection',true)
            FROM items i WHERE i.user_id=recipient AND i.project_id IS NOT NULL AND i.id IN (row_data->>'task_id',before_row->>'task_id');
            RETURN NULL;
        ELSIF TG_TABLE_NAME='workers' THEN RETURN NULL; END IF;
    END IF;
    INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
        SELECT DISTINCT 'project.updated',recipient,'project',project_id,jsonb_build_object('operation','update','task_projection',true)
        FROM (VALUES (row_data->>'project_id'),(before_row->>'project_id')) AS ids(project_id) WHERE project_id IS NOT NULL;
    RETURN NULL;
END $$;
CREATE TRIGGER task_projection_event AFTER INSERT OR UPDATE OR DELETE ON items
    FOR EACH ROW EXECUTE FUNCTION skiff_task_projection_event();
CREATE TRIGGER task_projection_event AFTER INSERT OR UPDATE OR DELETE ON workers
    FOR EACH ROW EXECUTE FUNCTION skiff_task_projection_event();
CREATE TRIGGER task_projection_event AFTER INSERT OR UPDATE OR DELETE ON task_cards
    FOR EACH ROW EXECUTE FUNCTION skiff_task_projection_event();
CREATE TRIGGER task_projection_event AFTER UPDATE OR DELETE ON bot_sessions
    FOR EACH ROW EXECUTE FUNCTION skiff_task_projection_event();
CREATE TRIGGER task_projection_event AFTER UPDATE ON agent_nodes
    FOR EACH ROW EXECUTE FUNCTION skiff_task_projection_event();

-- Private, expandable account profile. Storage object identities remain in Core.
CREATE TABLE user_profiles (
    user_id text PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    avatar_file_id text UNIQUE,
    avatar_sha256 text,
    avatar_mime text,
    avatar_updated_at timestamptz,
    avatar_batch_id text,
    avatar_upload_id text,
    updated_at timestamptz NOT NULL DEFAULT now(),
    preferred_locale text,
    preferred_timezone text,
    CONSTRAINT user_profiles_avatar_complete CHECK (
        (avatar_file_id IS NULL AND avatar_sha256 IS NULL AND avatar_mime IS NULL AND avatar_updated_at IS NULL AND avatar_batch_id IS NULL AND avatar_upload_id IS NULL)
        OR (avatar_file_id IS NOT NULL AND avatar_sha256 IS NOT NULL AND avatar_mime IS NOT NULL AND avatar_updated_at IS NOT NULL AND avatar_batch_id IS NOT NULL AND avatar_upload_id IS NOT NULL)),
    CONSTRAINT user_profiles_avatar_sha256_check CHECK (avatar_sha256 ~ '^[0-9a-f]{64}$'),
    CONSTRAINT user_profiles_avatar_mime_check CHECK (avatar_mime IN ('image/png','image/jpeg','image/webp')),
    CONSTRAINT user_profiles_avatar_identity_check CHECK (avatar_file_id ~ '^[a-zA-Z0-9_-]{1,128}$' AND avatar_batch_id ~ '^[a-zA-Z0-9_-]{1,128}$' AND avatar_upload_id ~ '^[a-zA-Z0-9_-]{1,128}$')
);

-- A declared upload remains here until its profile reference commits.
-- Retired objects also enter this queue, including on account cascade deletion.
-- No user FK: cleanup must survive deletion of the account itself.
CREATE TABLE user_avatar_cleanup (
    file_id text PRIMARY KEY CHECK (file_id ~ '^[a-zA-Z0-9_-]{1,128}$'),
    user_id text NOT NULL,
    batch_id text NOT NULL CHECK (batch_id ~ '^[a-zA-Z0-9_-]{1,128}$'),
    upload_id text NOT NULL CHECK (upload_id ~ '^[a-zA-Z0-9_-]{1,128}$'),
    sha256 text NOT NULL CHECK (sha256 ~ '^[0-9a-f]{64}$'),
    next_attempt_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX user_avatar_cleanup_user ON user_avatar_cleanup(user_id);
CREATE INDEX user_avatar_cleanup_due ON user_avatar_cleanup(next_attempt_at,file_id);

CREATE FUNCTION skiff_user_profile_event() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    recipient text;
BEGIN
    IF TG_OP = 'UPDATE' AND NEW IS NOT DISTINCT FROM OLD THEN RETURN NULL; END IF;
    IF TG_OP <> 'INSERT' AND OLD.avatar_file_id IS NOT NULL
       AND (TG_OP = 'DELETE' OR OLD.avatar_file_id IS DISTINCT FROM NEW.avatar_file_id) THEN
        INSERT INTO user_avatar_cleanup(file_id,user_id,batch_id,upload_id,sha256)
        VALUES(OLD.avatar_file_id,OLD.user_id,OLD.avatar_batch_id,OLD.avatar_upload_id,OLD.avatar_sha256)
        ON CONFLICT(file_id) DO NOTHING;
    END IF;
    IF TG_OP = 'DELETE' THEN recipient := OLD.user_id; ELSE recipient := NEW.user_id; END IF;
    INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
    VALUES('profile.updated',recipient,'profile',recipient,jsonb_build_object('operation',lower(TG_OP)));
    RETURN NULL;
END $$;
CREATE TRIGGER user_profile_event AFTER INSERT OR UPDATE OR DELETE ON user_profiles
    FOR EACH ROW EXECUTE FUNCTION skiff_user_profile_event();

-- Domain facts are committed alongside the state change. This outbox has
-- no dependency on whether a Pai currently subscribes to that fact.
CREATE TABLE domain_event_outbox (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    message_id text NOT NULL UNIQUE CHECK (message_id<>''),
    subject text NOT NULL CHECK (subject='skiff.events.'||event_type),
    event_type text NOT NULL CHECK (event_type IN ('device.joined','device.online','device.offline','worker.dispatched','worker.waiting_user','worker.succeeded','worker.failed','worker.canceled')),
    user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    payload jsonb NOT NULL CHECK (jsonb_typeof(payload)='object'),
    created_at timestamptz NOT NULL,
    published_at timestamptz,
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts>=0),
    last_error text,
    next_attempt_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX domain_event_outbox_due ON domain_event_outbox(next_attempt_at,id) WHERE published_at IS NULL;

CREATE TABLE domain_event_inbox (
    consumer text NOT NULL CHECK (consumer<>''),
    message_id text NOT NULL CHECK (message_id<>''),
    subject text NOT NULL CHECK (subject<>''),
    processed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY(consumer,message_id)
);

CREATE FUNCTION skiff_publish_domain_event(event_id text, event_type text, account_id text, event_time timestamptz, event_data jsonb) RETURNS void LANGUAGE sql AS $$
    INSERT INTO domain_event_outbox(message_id,subject,event_type,user_id,payload,created_at)
    VALUES(event_id,'skiff.events.'||event_type,event_type,account_id,event_data,event_time)
    ON CONFLICT(message_id) DO NOTHING
$$;

CREATE FUNCTION skiff_worker_domain_event() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    event_id text;
    event_time timestamptz;
    event_data jsonb;
BEGIN
    event_data := jsonb_build_object('worker_id',NEW.id,'bot_id',NEW.bot_id,'node_id',NEW.node_id,'session_id',NEW.session_id,'status',NEW.status);
    IF TG_OP='INSERT' THEN
        PERFORM skiff_publish_domain_event(gen_random_uuid()::text,'worker.dispatched',NEW.user_id,clock_timestamp(),event_data);
    ELSIF NEW.status=OLD.status OR OLD.status IN ('succeeded','failed','canceled') THEN
        RETURN NEW;
    END IF;
    IF NEW.status IN ('waiting_user','succeeded','failed','canceled') THEN
        event_id := gen_random_uuid()::text;
        event_time := clock_timestamp();
        PERFORM skiff_publish_domain_event(event_id,'worker.'||NEW.status,NEW.user_id,event_time,event_data);
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER worker_domain_event AFTER INSERT OR UPDATE OF status ON workers FOR EACH ROW EXECUTE FUNCTION skiff_worker_domain_event();

-- Stable admissions survive queue cancellation but not deletion of the owning session.
CREATE TABLE session_intent_receipts (
    user_id text NOT NULL,
    bot_id text NOT NULL,
    session_id text,
    scope text NOT NULL,
    intent_key text NOT NULL,
    request_hash text NOT NULL,
    result_id text NOT NULL,
    UNIQUE NULLS NOT DISTINCT(user_id,bot_id,session_id,scope,intent_key),
    FOREIGN KEY(user_id,bot_id) REFERENCES bots(user_id,id) ON DELETE CASCADE,
    FOREIGN KEY(user_id,bot_id,session_id) REFERENCES bot_sessions(user_id,bot_id,id) ON DELETE CASCADE
);

CREATE INDEX bot_sessions_turn_expiry ON bot_sessions(active_turn_expires_at) WHERE active_turn_id IS NOT NULL;

CREATE TABLE bot_memory_save_requests (
    id text PRIMARY KEY,
    user_id text NOT NULL,
    bot_id text NOT NULL,
    session_id text NOT NULL,
    turn_id text NOT NULL,
    source_message_id text NOT NULL,
    action text NOT NULL CHECK (action IN ('remember','update','forget','rename')),
    dedupe_key text NOT NULL,
    status text NOT NULL CHECK (status IN ('saved','noop','insufficient_evidence','failed','frozen')),
    result_summary text NOT NULL DEFAULT '',
    result_entry_id text NOT NULL DEFAULT '',
    result_revision bigint NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    UNIQUE (user_id,bot_id,source_message_id,action,dedupe_key),
    FOREIGN KEY (user_id,bot_id) REFERENCES bots(user_id,id) ON DELETE CASCADE
);

-- Legacy card lookup for clients opening a message by task.
CREATE INDEX decision_task ON session_messages ((question_card->>'task_id'),created_at DESC)
    WHERE question_card IS NOT NULL;

CREATE INDEX sessions_visible_recent ON bot_sessions(user_id,bot_id,last_message_at DESC,id)
    WHERE activated_at IS NOT NULL;
CREATE INDEX pending_decisions ON session_messages(session_id,id)
    WHERE card_status IS NULL AND question_card IS NOT NULL;

-- Visibility is a write-side invariant. Only an attachment-only draft
-- can become hidden again, after successful deletion of its last file.
CREATE FUNCTION activate_session() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE session_key text;
BEGIN
    IF TG_TABLE_NAME='session_attachments' THEN
        IF TG_OP='INSERT' THEN
            UPDATE bot_sessions SET activated_at=now(),attachment_only=true
             WHERE id=NEW.session_id AND activated_at IS NULL;
        ELSE
            UPDATE bot_sessions SET activated_at=NULL,attachment_only=false
             WHERE id=OLD.session_id AND attachment_only AND NOT EXISTS
               (SELECT FROM session_attachments WHERE session_id=OLD.session_id);
        END IF;
        RETURN NULL;
    END IF;
    IF TG_TABLE_NAME='bot_sessions' THEN
        NEW.activated_at := coalesce(NEW.activated_at,now());
        NEW.attachment_only := false;
        RETURN NEW;
    ELSIF TG_TABLE_NAME='user_notifications' THEN
        session_key := NEW.resource_id;
    ELSE
        session_key := NEW.session_id;
    END IF;
    UPDATE bot_sessions SET activated_at=coalesce(activated_at,now()),attachment_only=false
     WHERE id=session_key AND (activated_at IS NULL OR attachment_only);
    RETURN NULL;
END $$;

CREATE TRIGGER activate_session BEFORE UPDATE OF title,source_bot_id,connector_id ON bot_sessions
    FOR EACH ROW WHEN ((NEW.activated_at IS NULL OR NEW.attachment_only) AND
        (NEW.title,NEW.source_bot_id,NEW.connector_id) IS DISTINCT FROM (OLD.title,OLD.source_bot_id,OLD.connector_id)) EXECUTE FUNCTION activate_session();
CREATE TRIGGER activate_session AFTER INSERT OR DELETE ON session_attachments FOR EACH ROW EXECUTE FUNCTION activate_session();
CREATE TRIGGER activate_session AFTER INSERT ON user_notifications FOR EACH ROW WHEN (NEW.resource_type='session') EXECUTE FUNCTION activate_session();
CREATE TRIGGER activate_session AFTER INSERT ON session_messages FOR EACH ROW EXECUTE FUNCTION activate_session();
CREATE TRIGGER activate_session AFTER INSERT ON items FOR EACH ROW EXECUTE FUNCTION activate_session();
CREATE TRIGGER activate_session AFTER INSERT ON workers FOR EACH ROW EXECUTE FUNCTION activate_session();
CREATE TRIGGER activate_session AFTER INSERT ON connector_inbox FOR EACH ROW EXECUTE FUNCTION activate_session();
CREATE TRIGGER activate_session AFTER INSERT ON scheduled_tasks FOR EACH ROW EXECUTE FUNCTION activate_session();
CREATE TRIGGER activate_session AFTER INSERT ON bot_webhook_event_sessions FOR EACH ROW EXECUTE FUNCTION activate_session();

-- Only encrypted values are stored. Grants cannot cross accounts.
CREATE TABLE user_secrets (
    user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    id text NOT NULL,
    handle text NOT NULL,
    name text NOT NULL,
    kind text NOT NULL CHECK (kind IN ('env','file')),
    env_var_name text NOT NULL,
    file_name text NOT NULL DEFAULT '',
    description text NOT NULL DEFAULT '',
    enabled boolean NOT NULL DEFAULT true,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    ciphertext bytea NOT NULL,
    nonce bytea NOT NULL,
    wrapped_dek bytea NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    last_used_at timestamptz,
    PRIMARY KEY (user_id,id),
    UNIQUE (user_id,handle)
);

CREATE TABLE user_secret_grants (
    user_id text NOT NULL,
    secret_id text NOT NULL,
    bot_id text NOT NULL,
    PRIMARY KEY (user_id,secret_id,bot_id),
    FOREIGN KEY (user_id,secret_id) REFERENCES user_secrets(user_id,id) ON DELETE CASCADE,
    FOREIGN KEY (user_id,bot_id) REFERENCES bots(user_id,id) ON DELETE CASCADE
);
CREATE INDEX user_secret_grants_bot ON user_secret_grants (user_id,bot_id);

-- The first winning terminal transition and its reverse edge commit together.
CREATE FUNCTION card_transition() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    parent task_cards;
    original task_cards;
    current_epoch bigint;
BEGIN
    IF TG_OP='UPDATE' THEN
        IF OLD.status IN ('done','failed','canceled') AND (NEW.status,NEW.result_summary,NEW.error_message,NEW.attachments)
            IS DISTINCT FROM (OLD.status,OLD.result_summary,OLD.error_message,OLD.attachments) THEN
            RAISE EXCEPTION 'terminal card' USING ERRCODE='23514';
        END IF;
        IF (NEW.id,NEW.user_id,NEW.created_seq,NEW.created_at,NEW.task_epoch,NEW.secret_refs,NEW.origin_message_id,NEW.root_id,NEW.parent_id,NEW.reply_to_card_id,NEW.kind,NEW.depth,NEW.origin,NEW.grant_ref,NEW.need_callback,
            NEW.from_kind,NEW.from_bot_id,NEW.origin_session_id,NEW.to_kind,NEW.to_bot_id,NEW.target_session_id,NEW.node_id,NEW.description)
          IS DISTINCT FROM
           (OLD.id,OLD.user_id,OLD.created_seq,OLD.created_at,OLD.task_epoch,OLD.secret_refs,OLD.origin_message_id,OLD.root_id,OLD.parent_id,OLD.reply_to_card_id,OLD.kind,OLD.depth,OLD.origin,OLD.grant_ref,OLD.need_callback,
            OLD.from_kind,OLD.from_bot_id,OLD.origin_session_id,OLD.to_kind,OLD.to_bot_id,OLD.target_session_id,OLD.node_id,OLD.description) THEN
            RAISE EXCEPTION 'immutable card scope' USING ERRCODE='23514';
        END IF;
        NEW.updated_at:=clock_timestamp();
        IF NEW.status IN ('done','failed','canceled') THEN
            NEW.completed_at:=coalesce(OLD.completed_at,NEW.updated_at);
            NEW.lease_until:=NULL;
        END IF;
        RETURN NEW;
    END IF;
    SELECT epoch INTO current_epoch FROM items WHERE user_id=NEW.user_id AND id=NEW.task_id FOR UPDATE;
    NEW.task_epoch:=coalesce(NEW.task_epoch,current_epoch);
    IF NEW.kind='receipt' THEN
        SELECT * INTO STRICT original FROM task_cards WHERE user_id=NEW.user_id AND id=NEW.reply_to_card_id;
        IF NOT original.need_callback OR original.status NOT IN ('done','failed') OR
           (NEW.task_id,NEW.task_epoch,NEW.root_id,NEW.parent_id,NEW.depth,NEW.origin,NEW.grant_ref,NEW.from_kind,NEW.from_bot_id,NEW.origin_session_id,NEW.to_bot_id,NEW.target_session_id,NEW.node_id,NEW.attachments)
           IS DISTINCT FROM
           (original.task_id,original.task_epoch,original.root_id,original.parent_id,original.depth,original.origin,original.grant_ref,original.to_kind,original.to_bot_id,original.target_session_id,original.from_bot_id,original.origin_session_id,original.node_id,original.attachments) THEN
            RAISE EXCEPTION 'invalid reverse edge' USING ERRCODE='23514';
        END IF;
        IF current_epoch IS DISTINCT FROM NEW.task_epoch OR (NEW.grant_ref IS NOT NULL AND NOT EXISTS(SELECT FROM live_ingress WHERE user_id=NEW.user_id AND grant_id=NEW.grant_ref)) THEN
            NEW.status:='canceled'; NEW.completed_at:=clock_timestamp();
        END IF;
    ELSIF NEW.parent_id IS NOT NULL THEN
        SELECT * INTO STRICT parent FROM task_cards WHERE user_id=NEW.user_id AND id=NEW.parent_id;
        NEW.root_id:=parent.root_id;
        NEW.origin:=parent.origin;
        NEW.grant_ref:=parent.grant_ref;
        NEW.depth:=parent.depth+CASE WHEN NEW.to_kind='pai' THEN 1 ELSE 0 END;
        IF parent.status NOT IN ('pending','running') THEN RAISE EXCEPTION 'inactive parent'; END IF;
        IF NEW.kind='request' AND ((SELECT count(*) FROM task_cards WHERE user_id=NEW.user_id AND root_id=NEW.root_id AND kind='request')>=16
            OR EXISTS(SELECT FROM task_cards WHERE user_id=NEW.user_id AND id=NEW.root_id AND created_at<now()-interval '24 hours')) THEN
            RAISE EXCEPTION 'card budget exceeded' USING ERRCODE='23514';
        END IF;
    ELSIF NEW.root_id<>NEW.id OR NEW.depth<>1 THEN
        RAISE EXCEPTION 'invalid root';
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER card_guard BEFORE INSERT OR UPDATE ON task_cards FOR EACH ROW EXECUTE FUNCTION card_transition();

CREATE FUNCTION card_result() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    receipt text;
    anchor text;
BEGIN
    IF NEW.origin_message_id IS NOT NULL AND TG_OP='UPDATE' THEN
        INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
        SELECT 'message.created',NEW.user_id,'message',m.id,jsonb_build_object('session_id',m.session_id,'operation','update')
        FROM session_messages m WHERE m.id=NEW.origin_message_id;
    END IF;
    -- A stopped child has no reverse edge. A parked parent must not wait
    -- forever for it. Never interrupt an active turn or an unrelated sibling.
    IF NEW.status='canceled' AND OLD.status IN ('pending','running') AND (NEW.need_callback OR NEW.kind='receipt') THEN
        UPDATE task_cards p SET status='canceled'
        WHERE p.user_id=NEW.user_id AND p.id=NEW.parent_id AND p.to_kind='pai'
          AND p.status='running' AND p.turn_id IS NULL
          AND NOT EXISTS(SELECT FROM task_cards child WHERE child.user_id=p.user_id AND child.parent_id=p.id
                         AND child.status IN ('pending','running') AND (child.need_callback OR child.kind='receipt'));
    END IF;
    IF NEW.status='canceled' AND NEW.schedule_id IS NOT NULL AND OLD.turn_id IS NULL THEN
        UPDATE scheduled_tasks SET running_at=NULL,last_run_status='failed',updated_at=clock_timestamp(),
            enabled=enabled AND schedule_kind<>'once',status=CASE WHEN schedule_kind='once' THEN 'paused' ELSE status END
        WHERE user_id=NEW.user_id AND id=NEW.schedule_id;
    END IF;
    IF TG_OP='UPDATE' AND NEW.need_callback AND OLD.status IN ('pending','running') AND NEW.status IN ('done','failed') THEN
        receipt:=coalesce((SELECT result_ref FROM decisions WHERE user_id=NEW.user_id AND id=NEW.id AND kind='task-question'),replace(gen_random_uuid()::text,'-',''));
        anchor:=replace(gen_random_uuid()::text,'-','');
        INSERT INTO task_cards(user_id,id,task_id,task_epoch,kind,purpose,from_kind,from_bot_id,origin_session_id,origin_message_id,
            to_bot_id,target_session_id,node_id,root_id,parent_id,reply_to_card_id,depth,origin,grant_ref,title,description,attachments,need_callback)
        VALUES(NEW.user_id,receipt,NEW.task_id,NEW.task_epoch,'receipt',NEW.purpose,NEW.to_kind,NEW.to_bot_id,NEW.target_session_id,anchor,
            NEW.from_bot_id,NEW.origin_session_id,NEW.node_id,NEW.root_id,NEW.parent_id,NEW.id,NEW.depth,NEW.origin,NEW.grant_ref,NEW.title,
            left(coalesce(nullif(NEW.result_summary,''),nullif(NEW.error_message,''),NEW.status),1600),NEW.attachments,false);
        INSERT INTO session_messages(id,session_id,role,content,created_at)
        SELECT anchor,NEW.origin_session_id,'assistant','',created_at FROM task_cards
        WHERE user_id=NEW.user_id AND id=receipt AND status='pending';
    END IF;
    RETURN NULL;
END $$;
CREATE TRIGGER result_card AFTER UPDATE OF status ON task_cards FOR EACH ROW EXECUTE FUNCTION card_result();

-- Protocol state is authoritative for execution and live approvals only.
CREATE FUNCTION adapter_card() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    state text;
    parent text;
    sender text;
    source text;
    summary text;
    refs jsonb;
    current_grant text;
BEGIN
    IF TG_OP='UPDATE' AND OLD.status=NEW.status THEN RETURN NULL; END IF;
    IF TG_TABLE_NAME='workers' THEN
        state:=CASE NEW.status WHEN 'queued' THEN 'pending' WHEN 'succeeded' THEN 'done' WHEN 'waiting_user' THEN 'running' ELSE NEW.status END;
        IF TG_OP='INSERT' THEN
            INSERT INTO task_cards(user_id,id,task_id,task_epoch,root_id,parent_id,purpose,origin,from_bot_id,origin_session_id,origin_message_id,
                 to_kind,node_id,project_id,status,title,description,created_at,need_callback,grant_ref,secret_refs,attachments)
            VALUES(NEW.user_id,NEW.id,NEW.task_id,NEW.task_epoch,NEW.id,NEW.collaboration_id,'execution',NEW.root_origin,NEW.bot_id,NEW.session_id,NEW.message_id,
                 'device',NEW.node_id,NEW.project_id,state,NEW.task_title,NEW.task,NEW.created_at,
                 NEW.session_id IS NOT NULL AND coalesce(nullif(current_setting('paico.callback',true),'')::boolean,true)
                 AND NOT EXISTS(SELECT FROM bot_webhook_deliveries WHERE session_id=NEW.session_id),
                 nullif(current_setting('paico.grant',true),''),coalesce(nullif(current_setting('paico.refs',true),'')::jsonb,'[]'),
                 coalesce(nullif(current_setting('paico.attachments',true),'')::jsonb,'[]'));
            RETURN NULL;
        END IF;
        summary:=left(regexp_replace(NEW.log_summary,'(token|authorization|password|secret|api[_-]?key)[[:space:]]*[:=][[:space:]]*[^[:space:]]+', '\1=[redacted]', 'gi'),1600);
        SELECT jsonb_build_array(jsonb_build_object('kind','report','ref',report_id,'task_id',task_id,'epoch',task_epoch,
                'digest',digest,'size',size_bytes,'display_name',filename)) INTO refs
        FROM task_reports WHERE user_id=NEW.user_id AND worker_id=NEW.id AND connection_id IS NULL;
    ELSE
        state:=CASE WHEN NEW.status='pending' THEN 'pending' WHEN NEW.status IN ('expired','revoked') THEN 'canceled' ELSE 'done' END;
        IF TG_OP='INSERT' THEN
            SELECT bot_id INTO sender FROM bot_sessions WHERE id=NEW.session_id;
            SELECT id INTO parent FROM task_cards WHERE user_id=NEW.user_id AND target_session_id=NEW.session_id AND turn_id=NEW.turn_id AND status='running';
            IF NEW.kind='worker-decision' THEN
                SELECT id INTO parent FROM task_cards WHERE user_id=NEW.user_id AND id=NEW.target_id AND to_kind='device' AND status IN ('pending','running');
            END IF;
            SELECT origin,grant_id INTO source,current_grant FROM live_ingress WHERE user_id=NEW.user_id AND task_id=NEW.task_id AND session_id=NEW.session_id;
            INSERT INTO task_cards(user_id,id,task_id,task_epoch,root_id,parent_id,kind,purpose,origin,grant_ref,from_bot_id,origin_session_id,
                   origin_message_id,to_kind,status,title,description,need_callback)
            VALUES(NEW.user_id,NEW.id,NEW.task_id,NEW.task_epoch,NEW.id,parent,'decision',NEW.kind,coalesce(source,'owner_workbench'),current_grant,
                   sender,NEW.session_id,NEW.id,'owner',state,coalesce(NEW.payload_json#>>'{card,title}',''),
                   coalesce(NEW.payload_json#>>'{card,description}',NEW.payload_json#>>'{card,title}',''),NEW.kind='task-question');
            RETURN NULL;
        END IF;
        SELECT concat_ws(' ',question_card#>>'{worker_decision,answer,option_label}',question_card#>>'{worker_decision,answer,custom_input}')
           INTO summary FROM session_messages WHERE id=NEW.id;
    END IF;
    UPDATE task_cards SET status=state,result_summary=coalesce(nullif(summary,''),NEW.status),started_at=coalesce(started_at,clock_timestamp()),
       attachments=attachments||coalesce(refs,'[]'::jsonb)
    WHERE user_id=NEW.user_id AND id=NEW.id AND status IN ('pending','running');
    RETURN NULL;
END $$;
CREATE TRIGGER execution_card AFTER INSERT OR UPDATE OF status ON workers FOR EACH ROW EXECUTE FUNCTION adapter_card();
CREATE TRIGGER owner_card AFTER INSERT OR UPDATE OF status ON decisions FOR EACH ROW EXECUTE FUNCTION adapter_card();

CREATE FUNCTION stop_task_schedule() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.status IN ('done','canceled') AND OLD.status<>NEW.status THEN
        UPDATE scheduled_tasks SET status='paused',enabled=false,next_run_at=NULL WHERE user_id=NEW.user_id AND task_id=NEW.id;
        DELETE FROM schedule_run_requests WHERE user_id=NEW.user_id AND schedule_id IN (SELECT id FROM scheduled_tasks WHERE user_id=NEW.user_id AND task_id=NEW.id);
    ELSIF NEW.epoch<>OLD.epoch THEN
        UPDATE task_cards SET status='canceled' WHERE user_id=NEW.user_id AND task_id=NEW.id AND task_epoch<>NEW.epoch AND status IN ('pending','running') AND to_kind='pai';
        UPDATE scheduled_tasks SET running_at=NULL WHERE user_id=NEW.user_id AND task_id=NEW.id;
    END IF;
    RETURN NULL;
END $$;
CREATE TRIGGER schedule_closure AFTER UPDATE OF status ON items FOR EACH ROW EXECUTE FUNCTION stop_task_schedule();
