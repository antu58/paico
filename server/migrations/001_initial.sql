-- Skiff v0.1: complete baseline for a fresh database.
-- All objects are created in the connection's current schema.

-- Accounts, devices and managed execution engines

CREATE TABLE users (
    id text NOT NULL,
    subject text NOT NULL,
    created_at timestamptz DEFAULT now() NOT NULL,
    cloud_storage_quota_bytes bigint,
    CONSTRAINT users_pkey PRIMARY KEY (id),
    CONSTRAINT users_subject_key UNIQUE (subject)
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
    CONSTRAINT agent_nodes_default_worker_engine_check CHECK (((default_worker_engine IS NULL) OR (default_worker_engine = ANY (ARRAY['codex'::text, 'claude'::text, 'custom'::text, 'agy'::text, 'zcode'::text])))),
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
    CONSTRAINT node_agents_engine_check CHECK ((engine = ANY (ARRAY['codex'::text, 'claude'::text, 'custom'::text, 'agy'::text, 'zcode'::text]))),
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
    CONSTRAINT platform_cloud_agents_engine_check CHECK (engine IN ('codex', 'claude', 'agy', 'zcode')),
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
    chat_engine text NOT NULL DEFAULT '' CHECK (chat_engine IN ('','codex','claude','agy','zcode')),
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
    bootstrap_state jsonb,
    group_state jsonb,
    execution_state jsonb,
    project_relation_state jsonb,
    deleting_at timestamptz,
    chat_engine text,
    chat_model text NOT NULL DEFAULT '',
    chat_thinking text NOT NULL DEFAULT '',
    external_session_id text DEFAULT ''::text NOT NULL,
    source_bot_id text,
    collaboration_id text,
    CONSTRAINT bot_sessions_chat_engine_check CHECK (((chat_engine IS NULL) OR (chat_engine = ANY (ARRAY['codex'::text, 'claude'::text, 'agy'::text, 'zcode'::text])))),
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
    CONSTRAINT session_messages_attachment_count_check CHECK (((attachment_count >= 0) AND (attachment_count <= 5))),
    CONSTRAINT session_messages_interrupted_role_check CHECK ((NOT interrupted OR role = 'assistant')),
    CONSTRAINT session_messages_queue_check CHECK ((status <> 'queued' OR (role = 'user' AND turn_id IS NULL))),
    CONSTRAINT session_messages_role_check CHECK ((role = ANY (ARRAY['user'::text, 'assistant'::text]))),
    CONSTRAINT session_messages_status_check CHECK ((status = ANY (ARRAY['sending'::text, 'failed'::text, 'sent'::text, 'queued'::text]))),
    CONSTRAINT session_messages_pkey PRIMARY KEY (id)
);

CREATE UNIQUE INDEX collaboration_session_scope ON bot_sessions(user_id, bot_id, id);
CREATE UNIQUE INDEX collaboration_message_scope ON session_messages(session_id, id);

CREATE TABLE bot_collaborations (
    user_id text NOT NULL,
    id text NOT NULL,
    kind text NOT NULL CHECK (kind IN ('ask','delegate')),
    from_bot_id text NOT NULL,
    origin_session_id text NOT NULL,
    origin_message_id text NOT NULL,
    to_bot_id text NOT NULL,
    target_session_id text NOT NULL,
    project_id text,
    depends_on_id text,
    root_id text NOT NULL,
    parent_id text,
    depth integer NOT NULL CHECK (depth BETWEEN 1 AND 3),
    status text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','running','waiting_user','completed','failed','canceled')),
    title text NOT NULL,
    request_body text NOT NULL,
    progress_note text NOT NULL DEFAULT '' CHECK (char_length(progress_note) <= 240),
    result_summary text NOT NULL DEFAULT '' CHECK (char_length(result_summary) <= 1200),
    error_message text NOT NULL DEFAULT '',
    fallback_summary text CHECK (char_length(fallback_summary) <= 1200),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    started_at timestamptz,
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    completed_at timestamptz,
    PRIMARY KEY (user_id, id),
    UNIQUE (origin_message_id),
    CHECK (from_bot_id <> to_bot_id),
    CHECK (depends_on_id IS DISTINCT FROM id),
    CHECK ((depth = 1 AND parent_id IS NULL AND root_id = id) OR (depth > 1 AND parent_id IS NOT NULL AND root_id <> id)),
    FOREIGN KEY (user_id, from_bot_id, origin_session_id) REFERENCES bot_sessions(user_id, bot_id, id) ON DELETE CASCADE,
    FOREIGN KEY (user_id, to_bot_id, target_session_id) REFERENCES bot_sessions(user_id, bot_id, id) ON DELETE CASCADE,
    FOREIGN KEY (origin_session_id, origin_message_id) REFERENCES session_messages(session_id, id) ON DELETE CASCADE,
    FOREIGN KEY (user_id, project_id) REFERENCES projects(user_id,id) ON DELETE SET NULL (project_id),
    FOREIGN KEY (user_id, depends_on_id) REFERENCES bot_collaborations(user_id,id) ON DELETE SET NULL (depends_on_id),
    FOREIGN KEY (user_id, parent_id) REFERENCES bot_collaborations(user_id,id) ON DELETE CASCADE,
    FOREIGN KEY (user_id, root_id) REFERENCES bot_collaborations(user_id,id) ON DELETE CASCADE
);
CREATE INDEX collaboration_target_session ON bot_collaborations(user_id,target_session_id);
CREATE INDEX collaboration_target_active ON bot_collaborations(user_id, to_bot_id, created_at) WHERE status IN ('queued','running','waiting_user');
CREATE INDEX collaboration_origin_active ON bot_collaborations(user_id, origin_session_id, status);
CREATE INDEX collaboration_dependency ON bot_collaborations(user_id, depends_on_id) WHERE depends_on_id IS NOT NULL;
CREATE INDEX collaboration_parent ON bot_collaborations(user_id, parent_id) WHERE parent_id IS NOT NULL;

CREATE TABLE bot_collaboration_turns (
    id text PRIMARY KEY,
    user_id text NOT NULL,
    collaboration_id text,
    worker_id text,
    session_id text NOT NULL REFERENCES bot_sessions(id) ON DELETE CASCADE,
    kind text NOT NULL CHECK (kind IN ('request','receipt','worker_receipt')),
    body text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    turn_id text,
    available_at timestamptz NOT NULL DEFAULT now(),
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts>=0),
    CHECK ((kind='worker_receipt' AND worker_id IS NOT NULL AND collaboration_id IS NULL) OR
           (kind IN ('request','receipt') AND collaboration_id IS NOT NULL AND worker_id IS NULL)),
    FOREIGN KEY (user_id, collaboration_id) REFERENCES bot_collaborations(user_id,id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX collaboration_worker_receipt ON bot_collaboration_turns(user_id,worker_id) WHERE kind='worker_receipt';
CREATE INDEX collaboration_turn_session_queue ON bot_collaboration_turns(user_id, session_id, created_at, id);
ALTER TABLE bot_sessions ADD CONSTRAINT session_collaboration_source FOREIGN KEY (user_id,source_bot_id)
    REFERENCES bots(user_id,id) ON DELETE SET NULL (source_bot_id);
ALTER TABLE bot_sessions ADD CONSTRAINT session_collaboration FOREIGN KEY (user_id,collaboration_id)
    REFERENCES bot_collaborations(user_id,id) ON DELETE SET NULL (collaboration_id) DEFERRABLE INITIALLY DEFERRED;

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
    CONSTRAINT items_code_key UNIQUE (code),
    CONSTRAINT items_status_check CHECK (status IN ('planned','todo','doing','needs-you','done','canceled','blocked')),
    CONSTRAINT items_pkey PRIMARY KEY (user_id, id)
);

CREATE TABLE workers (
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
    FOREIGN KEY (user_id,collaboration_id) REFERENCES bot_collaborations(user_id,id) ON DELETE SET NULL (collaboration_id),
    task_title text DEFAULT ''::text NOT NULL,
    task_description text DEFAULT ''::text NOT NULL,
    started_at timestamptz,
    CONSTRAINT workers_pending_question_check CHECK ((((status = 'waiting_user'::text) AND (pending_question IS NOT NULL) AND (pending_question_id IS NOT NULL) AND (jsonb_typeof(pending_question) = 'object'::text) AND (pending_question_id ~ '^[a-f0-9]{32}$'::text)) OR ((status <> 'waiting_user'::text) AND (pending_question IS NULL) AND (pending_question_id IS NULL)))),
    CONSTRAINT workers_resume_history_check CHECK ((jsonb_typeof(resume_history) = 'array'::text)),
    CONSTRAINT workers_status_check CHECK ((status = ANY (ARRAY['queued'::text, 'running'::text, 'waiting_user'::text, 'succeeded'::text, 'failed'::text, 'canceled'::text]))),
    CONSTRAINT workers_thinking_check CHECK ((thinking = ANY (ARRAY[''::text, 'off'::text, 'minimal'::text, 'low'::text, 'medium'::text, 'high'::text, 'xhigh'::text, 'max'::text]))),
    CONSTRAINT workers_pkey PRIMARY KEY (user_id, id)
);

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

INSERT INTO platform_settings(key,value) VALUES ('cloud_storage','{}');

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
        IF TG_TABLE_NAME='bot_sessions' AND row_data - 'memory_seen_seq' = before_row - 'memory_seen_seq' THEN RETURN NEW; END IF;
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
        IF (TG_OP = 'UPDATE' AND (row_data->'bootstrap_state' IS DISTINCT FROM before_row->'bootstrap_state'
              OR row_data->'group_state' IS DISTINCT FROM before_row->'group_state'
              OR row_data->'execution_state' IS DISTINCT FROM before_row->'execution_state'
              OR row_data->'needs_you' IS DISTINCT FROM before_row->'needs_you'))
           OR (TG_OP = 'INSERT' AND (row_data->>'needs_you')::boolean) THEN
            INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
            VALUES('question.updated',recipient,'session',resource_key,summary);
        END IF;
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

CREATE FUNCTION hide_internal_skill_event() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.resource_type='skill' AND EXISTS (SELECT 1 FROM skills s WHERE s.id=NEW.resource_id AND s.user_id=NEW.user_id AND s.builtin) THEN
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

CREATE FUNCTION retain_workspace_change() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.type <> 'toast' AND NEW.resource_type <> 'transfer' THEN
        INSERT INTO workspace_change_log(event_id,user_id,transaction_id,type,resource_type,resource_id,session_id)
        VALUES(NEW.event_id,NEW.user_id,pg_current_xact_id(),NEW.type,NEW.resource_type,NEW.resource_id,NEW.payload->>'session_id');
    END IF;
    RETURN NULL;
END $$;

CREATE FUNCTION skiff_item_session_sync() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE item_user text; item_key text;
BEGIN
  IF TG_OP='DELETE' THEN
    item_user:=OLD.user_id; item_key:=OLD.id;
    UPDATE session_messages m SET card_status='expired'
      FROM bot_sessions s WHERE s.id=m.session_id AND s.user_id=item_user AND m.item_id=item_key;
  ELSE
    item_user:=NEW.user_id; item_key:=NEW.id;
    UPDATE session_messages m SET card_status=CASE WHEN NEW.status IN ('needs-you','blocked') THEN NULL ELSE 'confirmed' END
      FROM bot_sessions s WHERE s.id=m.session_id AND s.user_id=item_user AND m.item_id=item_key;
  END IF;
  UPDATE bot_sessions s SET needs_you=skiff_session_pending(s.id),updated_at=now()
    WHERE s.user_id=item_user AND EXISTS(SELECT 1 FROM session_messages m WHERE m.session_id=s.id AND m.item_id=item_key);
  RETURN NULL;
END $$;

CREATE FUNCTION skiff_session_pending(session_key text) RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT EXISTS (
   SELECT 1 FROM bot_sessions s WHERE s.id=session_key AND
     (EXISTS (SELECT 1 FROM bot_collaborations c WHERE c.user_id=s.user_id AND c.origin_session_id=s.id AND c.status='waiting_user')
      OR s.bootstrap_state IS NOT NULL OR s.execution_state IS NOT NULL OR s.group_state IS NOT NULL OR s.project_relation_state IS NOT NULL
      OR EXISTS (SELECT 1 FROM workers w WHERE w.user_id=s.user_id AND w.session_id=s.id AND w.status='waiting_user')
      OR EXISTS (SELECT 1 FROM session_messages m WHERE m.session_id=s.id AND m.question_card->>'kind'='worker-decision' AND m.card_status IS NULL)
      OR EXISTS (SELECT 1 FROM session_messages m JOIN items i ON i.user_id=s.user_id AND i.id=m.item_id
                 WHERE m.session_id=s.id AND i.status IN ('needs-you','blocked')))
 );
$$;

CREATE FUNCTION skiff_worker_started_at() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.started_at IS NULL AND NEW.status IN ('running','waiting_user') THEN
        NEW.started_at := NEW.updated_at;
    END IF;
    RETURN NEW;
END $$;

-- Shared sessions keep a separate attention state for each order. A worker
-- or child order from a different turn must not block the sender's card.
CREATE FUNCTION skiff_shared_collaboration_attention(owner_id text, order_id text) RETURNS void LANGUAGE sql AS $$
    WITH attention AS (
        SELECT EXISTS(SELECT 1 FROM workers WHERE user_id=owner_id AND collaboration_id=order_id AND status='waiting_user')
            OR EXISTS(SELECT 1 FROM bot_collaborations WHERE user_id=owner_id AND parent_id=order_id AND status='waiting_user') AS waiting
    )
    UPDATE bot_collaborations c SET status=CASE WHEN attention.waiting THEN 'waiting_user' ELSE 'running' END,updated_at=clock_timestamp()
      FROM bot_sessions s,attention
     WHERE c.user_id=owner_id AND c.id=order_id AND (s.user_id,s.id)=(c.user_id,c.target_session_id)
       AND s.collaboration_id IS DISTINCT FROM c.id AND c.status IN ('running','waiting_user')
       AND (c.status='waiting_user') IS DISTINCT FROM attention.waiting
$$;

CREATE FUNCTION skiff_worker_session_sync() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.session_id IS NULL THEN RETURN NEW; END IF;
  IF TG_OP='UPDATE' AND NEW.status=OLD.status AND NEW.log_summary=OLD.log_summary THEN RETURN NEW; END IF;
  IF NEW.collaboration_id IS NOT NULL THEN
    PERFORM skiff_shared_collaboration_attention(NEW.user_id,NEW.collaboration_id);
  END IF;
  IF NEW.message_id IS NOT NULL THEN
    UPDATE session_messages SET
      worker_ids=jsonb_build_array(NEW.id),
      workers=jsonb_build_array(jsonb_build_object('id',NEW.id,'activity_id',NEW.id,'task_id',NEW.task_id,'status',NEW.status,
        'summary',CASE WHEN NEW.status='succeeded' THEN NEW.log_summary ELSE '' END,
        'error',CASE WHEN NEW.status='failed' THEN NEW.log_summary ELSE '' END,'updated_at',NEW.updated_at))
    WHERE id=NEW.message_id AND session_id=NEW.session_id;
    INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
      VALUES('message.created',NEW.user_id,'message',NEW.message_id,jsonb_build_object('operation','update','session_id',NEW.session_id,'role','assistant'));
  END IF;
  IF NEW.status IN ('succeeded','failed','canceled','waiting_user') THEN
    UPDATE bot_sessions s SET status=CASE WHEN active_turn_id IS NOT NULL OR EXISTS(
      SELECT 1 FROM workers w WHERE w.user_id=NEW.user_id AND w.session_id=s.id AND w.status IN ('queued','running'))
      THEN 'running' ELSE 'idle' END,
      needs_you=CASE WHEN NEW.status='waiting_user' THEN true ELSE skiff_session_pending(s.id) END,
      unread_count=unread_count+1,has_unread=true,last_message_at=now(),
      last_message_preview=CASE WHEN NEW.status='waiting_user' THEN '任务执行需要你确认' WHEN NEW.status='succeeded' THEN '任务已完成' WHEN NEW.status='failed' THEN '任务执行失败' ELSE '任务已取消' END,
      updated_at=now()
    WHERE id=NEW.session_id AND user_id=NEW.user_id;
  ELSE
    UPDATE bot_sessions SET status='running',needs_you=skiff_session_pending(id),updated_at=now() WHERE id=NEW.session_id AND user_id=NEW.user_id;
  END IF;
  RETURN NEW;
END $$;

CREATE FUNCTION skiff_worker_terminal_cleanup() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.status IN ('succeeded','failed','canceled')
       AND (TG_OP='INSERT' OR OLD.status NOT IN ('succeeded','failed','canceled')) THEN
        DELETE FROM worker_commands
        WHERE user_id=NEW.user_id AND worker_id=NEW.id
          AND (delivered_at IS NOT NULL OR command_type='worker_resume');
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
CREATE TRIGGER hide_internal_skill_event BEFORE INSERT ON event_outbox FOR EACH ROW EXECUTE FUNCTION hide_internal_skill_event();
CREATE TRIGGER immutable_group_code BEFORE INSERT OR UPDATE ON project_groups FOR EACH ROW EXECUTE FUNCTION assign_project_code('PG');
CREATE TRIGGER immutable_project_code BEFORE INSERT OR UPDATE ON projects FOR EACH ROW EXECUTE FUNCTION assign_project_code('P');
CREATE TRIGGER immutable_skill_version BEFORE UPDATE ON skill_versions FOR EACH ROW EXECUTE FUNCTION prevent_skill_version_mutation();
CREATE TRIGGER item_session_sync AFTER DELETE OR UPDATE OF status ON items FOR EACH ROW EXECUTE FUNCTION skiff_item_session_sync();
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
CREATE TRIGGER worker_session_sync AFTER INSERT OR UPDATE ON workers FOR EACH ROW EXECUTE FUNCTION skiff_worker_session_sync();
CREATE TRIGGER worker_terminal_cleanup AFTER INSERT OR UPDATE OF status ON workers FOR EACH ROW EXECUTE FUNCTION skiff_worker_terminal_cleanup();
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

-- Keep the origin card and option B attention state in the same transaction.
CREATE FUNCTION skiff_collaboration_sync() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    receipt boolean;
    card jsonb;
BEGIN
    IF TG_OP='DELETE' THEN
        DELETE FROM session_messages WHERE session_id=OLD.origin_session_id AND id=OLD.origin_message_id;
        IF OLD.status='waiting_user' THEN
            IF OLD.parent_id IS NOT NULL THEN PERFORM skiff_shared_collaboration_attention(OLD.user_id,OLD.parent_id); END IF;
            UPDATE bot_sessions SET needs_you=skiff_session_pending(id) WHERE id=OLD.origin_session_id AND user_id=OLD.user_id;
        END IF;
        INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
        VALUES('collaboration.updated',OLD.user_id,'collaboration',OLD.id,jsonb_build_object('operation','delete','session_id',OLD.origin_session_id));
        RETURN OLD;
    END IF;
    IF TG_OP='UPDATE' AND (to_jsonb(NEW)-'fallback_summary')=(to_jsonb(OLD)-'fallback_summary') THEN RETURN NEW; END IF;
    card := jsonb_build_object('kind','bot-collaboration','collaboration',jsonb_build_object(
        'id',NEW.id,'kind',NEW.kind,'from_bot_id',NEW.from_bot_id,'to_bot_id',NEW.to_bot_id,
        'origin_session_id',NEW.origin_session_id,'target_session_id',NEW.target_session_id,'project_id',NEW.project_id,
        'title',NEW.title,'status',NEW.status,'progress_note',NEW.progress_note,'result_summary',NEW.result_summary,'error_message',NEW.error_message));
    UPDATE session_messages SET question_card=card
      WHERE id=NEW.origin_message_id AND session_id=NEW.origin_session_id AND question_card IS DISTINCT FROM card;
    receipt := NEW.status IN ('completed','failed') AND (TG_OP='INSERT' OR OLD.status<>NEW.status);
    IF receipt OR TG_OP='INSERT' OR (OLD.status<>NEW.status AND 'waiting_user' IN (OLD.status,NEW.status)) THEN
        UPDATE bot_sessions SET needs_you=CASE
              WHEN NEW.status='waiting_user' THEN true
              WHEN TG_OP='UPDATE' AND OLD.status='waiting_user' THEN skiff_session_pending(id)
              ELSE needs_you END,
            unread_count=unread_count+receipt::int, has_unread=has_unread OR receipt,
            last_message_at=CASE WHEN receipt OR TG_OP='INSERT' THEN clock_timestamp() ELSE last_message_at END,
            last_message_preview=CASE WHEN receipt THEN left(COALESCE(NULLIF(NEW.result_summary,''),NEW.title),160)
                WHEN TG_OP='INSERT' THEN left(NEW.title,160) ELSE last_message_preview END, updated_at=clock_timestamp()
          WHERE user_id=NEW.user_id AND id=NEW.origin_session_id;
    END IF;
    IF NEW.parent_id IS NOT NULL AND (TG_OP='INSERT' OR OLD.status<>NEW.status) THEN
        PERFORM skiff_shared_collaboration_attention(NEW.user_id,NEW.parent_id);
    END IF;
    -- The target session's projected status can change even if its Bot has no
    -- model turn, for example when canceling a queued request.
    IF TG_OP='UPDATE' AND (NEW.status IN ('queued','running','waiting_user')) <>
                          (OLD.status IN ('queued','running','waiting_user')) THEN
        INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
        VALUES('session.updated',NEW.user_id,'session',NEW.target_session_id,jsonb_build_object('bot_id',NEW.to_bot_id,'operation','update'));
    END IF;
    INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
    VALUES('collaboration.updated',NEW.user_id,'collaboration',NEW.id,jsonb_build_object('operation',lower(TG_OP),'session_id',NEW.origin_session_id));
    RETURN NEW;
END $$;

CREATE FUNCTION skiff_collaboration_target_attention() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE bot_collaborations SET status=CASE WHEN NEW.needs_you THEN 'waiting_user'
            WHEN started_at IS NULL THEN 'queued' ELSE 'running' END, updated_at=clock_timestamp()
     WHERE user_id=NEW.user_id AND id=NEW.collaboration_id AND target_session_id=NEW.id
       AND ((NEW.needs_you AND status IN ('queued','running')) OR (NOT NEW.needs_you AND status='waiting_user'));
    RETURN NEW;
END $$;

CREATE TRIGGER collaboration_sync AFTER INSERT OR UPDATE OR DELETE ON bot_collaborations FOR EACH ROW EXECUTE FUNCTION skiff_collaboration_sync();
CREATE TRIGGER collaboration_target_attention AFTER UPDATE OF needs_you ON bot_sessions FOR EACH ROW
    WHEN (OLD.needs_you IS DISTINCT FROM NEW.needs_you) EXECUTE FUNCTION skiff_collaboration_target_attention();

-- Fixed platform and workspace synchronization seed rows.

INSERT INTO platform_cloud_agents(engine, enabled)
VALUES ('codex', false), ('claude', false), ('agy', false), ('zcode', false)
ON CONFLICT (engine) DO NOTHING;

INSERT INTO workspace_sync_meta(singleton) VALUES (true) ON CONFLICT (singleton) DO NOTHING;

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
SELECT id,user_id,bot_id,public_id,name,config->>'adapter' AS adapter,config->>'permission' AS permission,
       config @> '{"legacy_inbound_token":true}' AS legacy_inbound_token,
       config->>'session_mode' AS session_mode,(config->>'rate_limit_per_hour')::integer AS rate_limit_per_hour,
       CASE WHEN enabled AND config @> '{"outbound_enabled":true,"reply_callback":true}'
            THEN config->>'target_url' ELSE '' END AS callback_url,
       enabled AND config @> '{"inbound_enabled":true}' AS enabled,
       inbound_secret_ciphertext AS secret_ciphertext,inbound_secret_hint AS secret_hint,
       default_session_id,last_called_at,last_signature_valid,last_status,last_session_id,last_delivery_id,total_calls,created_at,updated_at
FROM connectors WHERE kind='webhook' AND public_id IS NOT NULL;

ALTER TABLE bot_sessions
    ADD COLUMN connector_id text,
    ADD COLUMN connector_kind text CHECK (connector_kind IN ('feishu','wechat','webhook')),
    ADD COLUMN external_chat_id text,
    ADD COLUMN closed_at timestamptz,
    ADD FOREIGN KEY (user_id,bot_id,connector_id) REFERENCES connectors(user_id,bot_id,id) ON DELETE SET NULL (connector_id);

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
    state text NOT NULL CHECK (state IN ('queued','running','merged','reply','sending','done')),
    turn_id text,
    reply_text text NOT NULL DEFAULT '',
    attempts integer NOT NULL DEFAULT 0,
    available_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (user_id,connector_id,external_message_id),
    FOREIGN KEY (user_id,bot_id,connector_id) REFERENCES connectors(user_id,bot_id,id) ON DELETE CASCADE,
    FOREIGN KEY (user_id,bot_id,session_id) REFERENCES bot_sessions(user_id,bot_id,id) ON DELETE SET NULL (session_id)
);
CREATE INDEX connector_inbox_ready ON connector_inbox(seq) WHERE state='queued';
CREATE INDEX connector_inbox_session ON connector_inbox(session_id,seq) WHERE state='queued';
CREATE INDEX connector_inbox_delivery ON connector_inbox(user_id,connector_id,external_chat_id,seq) WHERE state IN ('reply','sending','queued','running');

-- Device confirmations can arrive after the model has already answered the IM.
-- An active IM turn includes the same hint in its correlated provider reply.
CREATE FUNCTION enqueue_im_attention() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO connector_inbox(user_id,bot_id,connector_id,session_id,external_chat_id,external_message_id,source_app_id,reply_id,sender_id,body,state,reply_text)
    SELECT c.user_id,c.bot_id,c.id,NEW.id,v.external_chat_id,'skiff.attention.'||gen_random_uuid(),c.app_id,'','','','reply','需要你在派派协作工作台确认，请打开此会话处理。'
    FROM connector_conversations v JOIN connectors c ON (c.user_id,c.id,c.bot_id)=(v.user_id,v.connector_id,v.bot_id)
    WHERE v.session_id=NEW.id AND c.enabled AND NEW.deleting_at IS NULL AND NEW.closed_at IS NULL
      AND v.last_activity_at>clock_timestamp()-interval '12 hours'
      AND NOT EXISTS(SELECT 1 FROM connector_inbox i WHERE i.session_id=NEW.id AND i.state='running');
    RETURN NEW;
END $$;
CREATE TRIGGER im_attention AFTER UPDATE OF needs_you ON bot_sessions FOR EACH ROW
    WHEN (NEW.needs_you AND NOT OLD.needs_you) EXECUTE FUNCTION enqueue_im_attention();


-- Native model turns retain the engine and directory generation admitted with
-- their lease, even when the conversation changes its next-turn configuration.
ALTER TABLE bot_sessions
    ADD COLUMN engine_generation integer NOT NULL DEFAULT 0 CHECK (engine_generation >= 0),
    ADD COLUMN engine_handoff jsonb,
    ADD COLUMN active_turn_engine text,
    ADD COLUMN active_turn_generation integer;
ALTER TABLE session_messages
    ADD COLUMN engine_switch jsonb,
    DROP CONSTRAINT session_messages_role_check,
    ADD CONSTRAINT session_messages_role_check CHECK (role IN ('user','assistant','system')),
    ADD CONSTRAINT session_messages_engine_switch_check CHECK (
        (role = 'system' AND engine_switch IS NOT NULL AND status = 'sent' AND NOT interrupted AND turn_id IS NULL AND reply_to_message_id IS NULL)
        OR (role <> 'system' AND engine_switch IS NULL));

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

-- Member memory is private to the owning account and member.
ALTER TABLE users ADD COLUMN memory_upkeep_enabled boolean NOT NULL DEFAULT true;
ALTER TABLE bots ADD COLUMN last_memory_upkeep_at timestamptz,
    ADD COLUMN last_memory_upkeep_message_at timestamptz;
ALTER TABLE bot_sessions ADD COLUMN memory_seen_seq bigint NOT NULL DEFAULT 0;

CREATE TABLE bot_memory_events (
    id bigserial PRIMARY KEY,
    user_id text NOT NULL,
    bot_id text NOT NULL,
    source_session_id text,
    action text NOT NULL CHECK (action IN ('remember','forget','replace','topic_update','topic_delete','upkeep')),
    summary text NOT NULL CHECK (char_length(summary) <= 300),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    FOREIGN KEY (user_id,bot_id) REFERENCES bots(user_id,id) ON DELETE CASCADE
);
CREATE INDEX bot_memory_events_member ON bot_memory_events(user_id,bot_id,id);

CREATE FUNCTION initialize_memory_seen_seq() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM pg_advisory_xact_lock(hashtextextended(NEW.user_id,1));
    SELECT coalesce(max(id),0) INTO NEW.memory_seen_seq FROM bot_memory_events
        WHERE user_id=NEW.user_id AND bot_id=NEW.bot_id;
    RETURN NEW;
END $$;
CREATE TRIGGER initialize_memory_seen_seq BEFORE INSERT ON bot_sessions
    FOR EACH ROW EXECUTE FUNCTION initialize_memory_seen_seq();

-- A bounded lease fences both concurrent schedulers and late tool callbacks.
CREATE TABLE bot_memory_upkeep_leases (
    user_id text NOT NULL,
    bot_id text NOT NULL,
    turn_id text NOT NULL,
    expires_at timestamptz NOT NULL,
    PRIMARY KEY (user_id,bot_id),
    FOREIGN KEY (user_id,bot_id) REFERENCES bots(user_id,id) ON DELETE CASCADE
);

-- Workbench configuration and managed member profiles.
ALTER TABLE project_nodes ADD COLUMN relation_description text NOT NULL DEFAULT ''::text;
ALTER TABLE project_nodes ADD CONSTRAINT project_nodes_relation_description_check
    CHECK (char_length(relation_description)<=200 AND relation_description !~ '[[:cntrl:]]'
        AND relation_description !~ '[  ]'
        AND relation_description !~* '(password|passwd|api[ _-]?key|access[ _-]?token|refresh[ _-]?token|client[ _-]?secret|authorization|cookie|token|secret|密码|密钥|令牌)[[:space:]]*[:=：][[:space:]]*[^[:space:]]+'
        AND relation_description !~* '(sk-[a-z0-9_-]+|github_pat_[a-z0-9_]+|gh[pousr]_[a-z0-9_]+|eyJ[a-z0-9_.-]{8,}|(bearer|basic)[[:space:]]+[a-z0-9+/=.~-]+|-----BEGIN [^-]*PRIVATE KEY|[a-z][a-z0-9+.-]*://[^/[:space:]]+@|[?&](key|token|secret|signature)=)');
ALTER TABLE bot_collaborations ADD COLUMN root_origin text NOT NULL DEFAULT 'owner_workbench'::text
    CHECK (root_origin IN ('owner_workbench','external_im','external_webhook','schedule','memory_upkeep'));
ALTER TABLE workers ADD COLUMN root_origin text NOT NULL DEFAULT 'schedule'::text
    CHECK (root_origin IN ('owner_workbench','external_im','external_webhook','schedule','memory_upkeep'));
ALTER TABLE bots ADD COLUMN profile_seq bigint NOT NULL DEFAULT 0 CHECK (profile_seq>=0);
ALTER TABLE bot_sessions ADD COLUMN profile_seen_seq bigint NOT NULL DEFAULT 0 CHECK (profile_seen_seq>=0),
    ADD COLUMN workspace_action_state jsonb,
    ADD COLUMN close_after_turn_id text;

-- Existing collaboration origins predate the trusted watermark. Do not
-- retroactively grant write access to a chain whose root cannot be proven.
UPDATE bot_collaborations c SET root_origin=CASE
    WHEN EXISTS(SELECT 1 FROM bot_sessions s WHERE s.id=r.origin_session_id AND s.connector_kind IN ('feishu','wechat')) THEN 'external_im'
    WHEN EXISTS(SELECT 1 FROM bot_sessions s WHERE s.id=r.origin_session_id AND s.connector_kind='webhook') THEN 'external_webhook'
    ELSE 'schedule' END
FROM bot_collaborations r WHERE r.user_id=c.user_id AND r.id=c.root_id;
UPDATE workers w SET root_origin=c.root_origin FROM bot_collaborations c
    WHERE c.user_id=w.user_id AND c.id=w.collaboration_id;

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
CREATE OR REPLACE FUNCTION enqueue_workspace_event() RETURNS trigger LANGUAGE plpgsql AS $$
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
        IF (TG_OP = 'UPDATE' AND (row_data->'bootstrap_state' IS DISTINCT FROM before_row->'bootstrap_state'
              OR row_data->'group_state' IS DISTINCT FROM before_row->'group_state'
              OR row_data->'execution_state' IS DISTINCT FROM before_row->'execution_state'
              OR row_data->'workspace_action_state' IS DISTINCT FROM before_row->'workspace_action_state'
              OR row_data->'needs_you' IS DISTINCT FROM before_row->'needs_you'))
           OR (TG_OP = 'INSERT' AND (row_data->>'needs_you')::boolean) THEN
            INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
            VALUES('question.updated',recipient,'session',resource_key,summary);
        END IF;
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

CREATE OR REPLACE FUNCTION skiff_session_pending(session_key text) RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT EXISTS (
   SELECT 1 FROM bot_sessions s WHERE s.id=session_key AND
     (EXISTS (SELECT 1 FROM bot_collaborations c WHERE c.user_id=s.user_id AND c.origin_session_id=s.id AND c.status='waiting_user')
      OR s.bootstrap_state IS NOT NULL OR s.execution_state IS NOT NULL OR s.group_state IS NOT NULL OR s.project_relation_state IS NOT NULL OR s.workspace_action_state IS NOT NULL
      OR EXISTS (SELECT 1 FROM workers w WHERE w.user_id=s.user_id AND w.session_id=s.id AND w.status='waiting_user')
      OR EXISTS (SELECT 1 FROM session_messages m WHERE m.session_id=s.id AND m.question_card->>'kind'='worker-decision' AND m.card_status IS NULL)
      OR EXISTS (SELECT 1 FROM session_messages m JOIN items i ON i.user_id=s.user_id AND i.id=m.item_id
                 WHERE m.session_id=s.id AND i.status IN ('needs-you','blocked')))
 );
$$;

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
ALTER TABLE workers ADD COLUMN task_id text,
    ADD FOREIGN KEY (user_id,task_id) REFERENCES items(user_id,id) ON DELETE SET NULL (task_id);
ALTER TABLE bot_collaborations ADD COLUMN task_id text,
    ADD FOREIGN KEY (user_id,task_id) REFERENCES items(user_id,id) ON DELETE SET NULL (task_id);
CREATE INDEX workers_task ON workers(user_id,task_id,updated_at DESC);
CREATE INDEX collaborations_task ON bot_collaborations(user_id,task_id,updated_at DESC);

CREATE FUNCTION skiff_task_timestamps() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='UPDATE' THEN NEW.updated_at := clock_timestamp(); END IF;
    IF NEW.status IN ('done','canceled') THEN
        NEW.closed_at := coalesce(NEW.closed_at,clock_timestamp());
    ELSE NEW.closed_at := NULL; END IF;
    RETURN NEW;
END $$;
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
CREATE TRIGGER task_projection_event AFTER INSERT OR UPDATE OR DELETE ON bot_collaborations
    FOR EACH ROW EXECUTE FUNCTION skiff_task_projection_event();
CREATE TRIGGER task_projection_event AFTER UPDATE OR DELETE ON bot_sessions
    FOR EACH ROW EXECUTE FUNCTION skiff_task_projection_event();
CREATE TRIGGER task_projection_event AFTER UPDATE ON agent_nodes
    FOR EACH ROW EXECUTE FUNCTION skiff_task_projection_event();

-- Project projection invalidations do not require unrelated member/group data.
CREATE OR REPLACE FUNCTION retain_workspace_change() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.type <> 'toast' AND NEW.resource_type <> 'transfer' THEN
        INSERT INTO workspace_change_log(event_id,user_id,transaction_id,type,resource_type,resource_id,session_id)
        VALUES(NEW.event_id,NEW.user_id,pg_current_xact_id(),NEW.type,
            CASE WHEN NEW.type='project.updated' AND NEW.payload->>'task_projection'='true' THEN 'task_projection' ELSE NEW.resource_type END,
            NEW.resource_id,NEW.payload->>'session_id');
    END IF;
    RETURN NULL;
END $$;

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

-- Owner-managed business event subscriptions and bounded asynchronous delivery.
ALTER TABLE bot_sessions ADD COLUMN title_customized boolean NOT NULL DEFAULT false;
ALTER TABLE agent_nodes ADD COLUMN joined_notified_at timestamptz;
ALTER TABLE bot_collaborations DROP CONSTRAINT bot_collaborations_root_origin_check,
    ADD CONSTRAINT bot_collaborations_root_origin_check CHECK (root_origin IN ('owner_workbench','external_im','external_webhook','schedule','memory_upkeep','business_event'));
ALTER TABLE workers DROP CONSTRAINT workers_root_origin_check,
    ADD CONSTRAINT workers_root_origin_check CHECK (root_origin IN ('owner_workbench','external_im','external_webhook','schedule','memory_upkeep','business_event'));

CREATE TABLE bot_event_subscriptions (
    id text PRIMARY KEY,
    user_id text NOT NULL,
    bot_id text NOT NULL,
    event_type text NOT NULL CHECK (event_type IN ('device.joined','device.offline','device.online')),
    filters jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(filters)='object'),
    instruction text NOT NULL DEFAULT '' CHECK (char_length(instruction)<=4000),
    enabled boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (user_id,bot_id) REFERENCES bots(user_id,id) ON DELETE CASCADE
);
CREATE INDEX bot_event_subscriptions_bot_idx ON bot_event_subscriptions(user_id,bot_id);
CREATE INDEX bot_event_subscriptions_match_idx ON bot_event_subscriptions(user_id,event_type) WHERE enabled;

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

-- An automatic, single-use subscription, scoped to the original Pai/session.
CREATE TABLE worker_completion_listeners (
    user_id text NOT NULL,
    worker_id text NOT NULL,
    bot_id text NOT NULL,
    session_id text NOT NULL,
    terminal_message_id text,
    terminal_at timestamptz,
    PRIMARY KEY(user_id,worker_id),
    FOREIGN KEY (user_id,worker_id) REFERENCES workers(user_id,id) ON DELETE CASCADE,
    FOREIGN KEY (user_id,bot_id,session_id) REFERENCES bot_sessions(user_id,bot_id,id) ON DELETE CASCADE,
    CHECK ((terminal_message_id IS NULL)=(terminal_at IS NULL))
);
CREATE INDEX worker_completion_listener_session ON worker_completion_listeners(session_id,terminal_at) WHERE terminal_at IS NOT NULL;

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
        INSERT INTO worker_completion_listeners(user_id,worker_id,bot_id,session_id)
        SELECT NEW.user_id,NEW.id,s.bot_id,s.id FROM bot_sessions s
        WHERE (s.user_id,s.bot_id,s.id)=(NEW.user_id,NEW.bot_id,NEW.session_id) AND s.deleting_at IS NULL
        ON CONFLICT DO NOTHING;
        PERFORM skiff_publish_domain_event(gen_random_uuid()::text,'worker.dispatched',NEW.user_id,clock_timestamp(),event_data);
    ELSIF NEW.status=OLD.status OR OLD.status IN ('succeeded','failed','canceled') THEN
        RETURN NEW;
    END IF;
    IF NEW.status IN ('waiting_user','succeeded','failed','canceled') THEN
        event_id := gen_random_uuid()::text;
        event_time := clock_timestamp();
        PERFORM skiff_publish_domain_event(event_id,'worker.'||NEW.status,NEW.user_id,event_time,event_data);
        IF NEW.status IN ('succeeded','failed','canceled') THEN
            UPDATE worker_completion_listeners SET terminal_message_id=event_id,terminal_at=event_time
            WHERE user_id=NEW.user_id AND worker_id=NEW.id AND terminal_message_id IS NULL;
        END IF;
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

CREATE TABLE bot_event_subscription_cooldowns (
    subscription_id text NOT NULL REFERENCES bot_event_subscriptions(id) ON DELETE CASCADE,
    node_id text NOT NULL,
    last_triggered_at timestamptz NOT NULL,
    PRIMARY KEY(subscription_id,node_id)
);

-- Packaged skills may opt into ordinary user mounting. Internal role rules
-- remain hidden; the common skill library exposes opt-in packaged skills.
ALTER TABLE skills ADD COLUMN builtin_mountable boolean NOT NULL DEFAULT false;
CREATE OR REPLACE FUNCTION hide_internal_skill_event() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.resource_type='skill' AND EXISTS (SELECT 1 FROM skills s WHERE s.id=NEW.resource_id AND s.user_id=NEW.user_id AND s.builtin AND NOT s.builtin_mountable) THEN
        RETURN NULL;
    END IF;
    RETURN NEW;
END $$;

-- One-way requests still project the card and occupy the receiving session.
ALTER TABLE bot_collaborations ADD COLUMN expect_reply boolean NOT NULL DEFAULT true;

CREATE OR REPLACE FUNCTION skiff_session_pending(session_key text) RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT EXISTS (
   SELECT 1 FROM bot_sessions s WHERE s.id=session_key AND
     (EXISTS (SELECT 1 FROM bot_collaborations c WHERE c.user_id=s.user_id AND c.origin_session_id=s.id AND c.expect_reply AND c.status='waiting_user')
      OR s.bootstrap_state IS NOT NULL OR s.execution_state IS NOT NULL OR s.group_state IS NOT NULL OR s.project_relation_state IS NOT NULL OR s.workspace_action_state IS NOT NULL
      OR EXISTS (SELECT 1 FROM workers w WHERE w.user_id=s.user_id AND w.session_id=s.id AND w.status='waiting_user')
      OR EXISTS (SELECT 1 FROM session_messages m WHERE m.session_id=s.id AND m.question_card->>'kind' IN ('worker-decision','agent-approval') AND m.card_status IS NULL)
      OR EXISTS (SELECT 1 FROM session_messages m JOIN items i ON i.user_id=s.user_id AND i.id=m.item_id
                 WHERE m.session_id=s.id AND i.status IN ('needs-you','blocked')))
 );
$$;

CREATE OR REPLACE FUNCTION skiff_shared_collaboration_attention(owner_id text, order_id text) RETURNS void LANGUAGE sql AS $$
    WITH attention AS (
        SELECT EXISTS(SELECT 1 FROM workers WHERE user_id=owner_id AND collaboration_id=order_id AND status='waiting_user')
            OR EXISTS(SELECT 1 FROM bot_collaborations WHERE user_id=owner_id AND parent_id=order_id AND expect_reply AND status='waiting_user') AS waiting
    )
    UPDATE bot_collaborations c SET status=CASE WHEN attention.waiting THEN 'waiting_user' ELSE 'running' END,updated_at=clock_timestamp()
      FROM bot_sessions s,attention
     WHERE c.user_id=owner_id AND c.id=order_id AND (s.user_id,s.id)=(c.user_id,c.target_session_id)
       AND s.collaboration_id IS DISTINCT FROM c.id AND c.status IN ('running','waiting_user')
       AND (c.status='waiting_user') IS DISTINCT FROM attention.waiting
$$;

-- Interrupt/cancel can persist running even without a foreground lease.
-- Release it when the last collaboration holding that session leaves.
CREATE FUNCTION skiff_release_collaboration_session(owner_id text, session_key text) RETURNS void LANGUAGE sql AS $$
    UPDATE bot_sessions s SET status='idle',updated_at=clock_timestamp()
    WHERE s.user_id=owner_id AND s.id=session_key AND s.status='running' AND s.active_turn_id IS NULL
      AND NOT EXISTS(SELECT 1 FROM workers w WHERE w.user_id=s.user_id AND w.session_id=s.id
                     AND w.status IN ('queued','running','waiting_user'))
      AND NOT EXISTS(SELECT 1 FROM bot_collaborations c WHERE c.user_id=s.user_id
                     AND (c.target_session_id=s.id OR (c.origin_session_id=s.id AND c.expect_reply))
                     AND c.status IN ('queued','running','waiting_user'));
$$;

CREATE OR REPLACE FUNCTION skiff_collaboration_sync() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    receipt boolean;
    origin_waiting boolean := false;
    was_origin_waiting boolean := false;
    was_active boolean := false;
    active boolean;
    card jsonb;
BEGIN
    IF TG_OP <> 'INSERT' THEN
        was_active := OLD.status IN ('queued','running','waiting_user');
        was_origin_waiting := OLD.expect_reply AND OLD.status='waiting_user';
    END IF;
    IF TG_OP='DELETE' THEN
        DELETE FROM session_messages WHERE session_id=OLD.origin_session_id AND id=OLD.origin_message_id;
        IF was_origin_waiting THEN
            IF OLD.parent_id IS NOT NULL THEN PERFORM skiff_shared_collaboration_attention(OLD.user_id,OLD.parent_id); END IF;
            UPDATE bot_sessions SET needs_you=skiff_session_pending(id) WHERE id=OLD.origin_session_id AND user_id=OLD.user_id;
        END IF;
        IF was_active THEN
            IF OLD.expect_reply THEN PERFORM skiff_release_collaboration_session(OLD.user_id,OLD.origin_session_id); END IF;
            PERFORM skiff_release_collaboration_session(OLD.user_id,OLD.target_session_id);
            INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
            VALUES('session.updated',OLD.user_id,'session',OLD.target_session_id,jsonb_build_object('bot_id',OLD.to_bot_id,'operation','update'));
        END IF;
        INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
        VALUES('collaboration.updated',OLD.user_id,'collaboration',OLD.id,
            jsonb_build_object('operation','delete','session_id',OLD.origin_session_id,'expect_reply',OLD.expect_reply));
        RETURN OLD;
    END IF;
    IF TG_OP='UPDATE' AND (to_jsonb(NEW)-'fallback_summary')=(to_jsonb(OLD)-'fallback_summary') THEN RETURN NEW; END IF;
    card := jsonb_build_object('kind','bot-collaboration','collaboration',jsonb_build_object(
        'id',NEW.id,'kind',NEW.kind,'from_bot_id',NEW.from_bot_id,'to_bot_id',NEW.to_bot_id,
        'origin_session_id',NEW.origin_session_id,'target_session_id',NEW.target_session_id,'project_id',NEW.project_id,
        'title',NEW.title,'status',NEW.status,'progress_note',NEW.progress_note,'result_summary',NEW.result_summary,
        'error_message',NEW.error_message,'expect_reply',NEW.expect_reply), 'task_id',NEW.task_id,'activity_id',NEW.id);
    UPDATE session_messages SET question_card=card
      WHERE id=NEW.origin_message_id AND session_id=NEW.origin_session_id AND question_card IS DISTINCT FROM card;
    active := NEW.status IN ('queued','running','waiting_user');
    origin_waiting := NEW.expect_reply AND NEW.status='waiting_user';
    receipt := NEW.expect_reply AND NEW.status IN ('completed','failed') AND (TG_OP='INSERT' OR OLD.status<>NEW.status);
    IF receipt OR TG_OP='INSERT' OR origin_waiting<>was_origin_waiting THEN
        UPDATE bot_sessions SET needs_you=CASE
              WHEN origin_waiting THEN true
              WHEN was_origin_waiting THEN skiff_session_pending(id)
              ELSE needs_you END,
            unread_count=unread_count+receipt::int, has_unread=has_unread OR receipt,
            last_message_at=CASE WHEN receipt OR TG_OP='INSERT' THEN clock_timestamp() ELSE last_message_at END,
            last_message_preview=CASE WHEN receipt THEN left(COALESCE(NULLIF(NEW.result_summary,''),NEW.title),160)
                WHEN TG_OP='INSERT' THEN left(NEW.title,160) ELSE last_message_preview END, updated_at=clock_timestamp()
          WHERE user_id=NEW.user_id AND id=NEW.origin_session_id;
    END IF;
    IF NEW.parent_id IS NOT NULL AND origin_waiting<>was_origin_waiting THEN
        PERFORM skiff_shared_collaboration_attention(NEW.user_id,NEW.parent_id);
    END IF;
    IF was_active AND OLD.expect_reply AND NOT (active AND NEW.expect_reply) THEN
        PERFORM skiff_release_collaboration_session(NEW.user_id,NEW.origin_session_id);
    END IF;
    IF active<>was_active THEN
        IF NOT active THEN PERFORM skiff_release_collaboration_session(NEW.user_id,NEW.target_session_id); END IF;
        -- The target projection changes independently of the origin card.
        INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
        VALUES('session.updated',NEW.user_id,'session',NEW.target_session_id,jsonb_build_object('bot_id',NEW.to_bot_id,'operation','update'));
    END IF;
    INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
    VALUES('collaboration.updated',NEW.user_id,'collaboration',NEW.id,
        jsonb_build_object('operation',lower(TG_OP),'session_id',NEW.origin_session_id,'expect_reply',NEW.expect_reply));
    RETURN NEW;
END $$;

ALTER TABLE bot_sessions ADD COLUMN IF NOT EXISTS active_turn_expires_at timestamptz;
CREATE INDEX IF NOT EXISTS bot_sessions_turn_expiry ON bot_sessions(active_turn_expires_at) WHERE active_turn_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS worker_completion_listener_terminal ON worker_completion_listeners(terminal_at,user_id,worker_id) WHERE terminal_at IS NOT NULL;

CREATE TABLE IF NOT EXISTS bot_memory_save_requests (
    id text PRIMARY KEY,
    user_id text NOT NULL,
    bot_id text NOT NULL,
    session_id text NOT NULL,
    turn_id text NOT NULL,
    source_message_id text NOT NULL,
    action text NOT NULL CHECK (action IN ('remember','update','forget')),
    note text NOT NULL,
    topic text NOT NULL DEFAULT '',
    dedupe_key text NOT NULL,
    evidence_json jsonb NOT NULL,
    status text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','processing','saved','noop','insufficient_evidence','failed')),
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    next_retry_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    lease_until timestamptz,
    result_summary text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    UNIQUE (user_id,bot_id,source_message_id,action,dedupe_key),
    FOREIGN KEY (user_id,bot_id) REFERENCES bots(user_id,id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS bot_memory_save_pending ON bot_memory_save_requests(user_id,bot_id,created_at,id)
    WHERE status IN ('queued','processing');

ALTER TABLE bot_sessions ADD COLUMN IF NOT EXISTS external_session_audience text NOT NULL DEFAULT '';
ALTER TABLE session_messages ADD COLUMN IF NOT EXISTS history_audience text NOT NULL DEFAULT '';

-- User CLI profiles contain selections only. Never persist login secrets.
ALTER TABLE users ADD COLUMN IF NOT EXISTS cloud_preferences jsonb NOT NULL DEFAULT '{}';
ALTER TABLE users ADD COLUMN cloud_storage_updated_at timestamptz DEFAULT now() NOT NULL;
ALTER TABLE users ADD COLUMN default_upload_node_id text DEFAULT 'cloud'::text NOT NULL;
ALTER TABLE workers ADD COLUMN IF NOT EXISTS auth_kind text NOT NULL DEFAULT '';
ALTER TABLE agent_nodes DROP CONSTRAINT IF EXISTS agent_nodes_default_worker_engine_check,
    ADD CONSTRAINT agent_nodes_default_worker_engine_check CHECK (default_worker_engine IN ('codex','claude','custom','agy','zcode','gemini','copilot','cursor','kimi'));
ALTER TABLE node_agents DROP CONSTRAINT IF EXISTS node_agents_engine_check,
    ADD CONSTRAINT node_agents_engine_check CHECK (engine IN ('codex','claude','custom','agy','zcode','gemini','copilot','cursor','kimi'));
ALTER TABLE platform_cloud_agents DROP CONSTRAINT IF EXISTS platform_cloud_agents_engine_check,
    ADD CONSTRAINT platform_cloud_agents_engine_check CHECK (engine IN ('codex','claude','agy','zcode','gemini','copilot','cursor','kimi'));
ALTER TABLE bots DROP CONSTRAINT IF EXISTS bots_chat_engine_check,
    ADD CONSTRAINT bots_chat_engine_check CHECK (chat_engine IN ('','codex','claude','agy','zcode','gemini','copilot','cursor','kimi'));
ALTER TABLE bot_sessions DROP CONSTRAINT IF EXISTS bot_sessions_chat_engine_check,
    ADD CONSTRAINT bot_sessions_chat_engine_check CHECK (chat_engine IN ('','codex','claude','agy','zcode','gemini','copilot','cursor','kimi'));
INSERT INTO platform_cloud_agents(engine,enabled) VALUES ('gemini',false),('copilot',false),('cursor',false),('kimi',false) ON CONFLICT DO NOTHING;
INSERT INTO platform_settings(key,value) VALUES ('user_managed_models','true') ON CONFLICT DO NOTHING;

-- A decision has one status: the message's card_status. The activity
-- projection follows its task, never the session's aggregate attention flag.
CREATE INDEX decision_task ON session_messages ((question_card->>'task_id'),created_at DESC)
    WHERE question_card IS NOT NULL;
CREATE FUNCTION bind_decision_activity() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    owner_id text;
    pai text;
    task_key text;
    worker text;
    turn_key text;
    card jsonb := NEW.question_card;
BEGIN
    IF NEW.role <> 'assistant' OR NEW.card_status IS NOT NULL THEN RETURN NEW; END IF;
    IF NEW.execution_route IS NOT NULL THEN
        card := jsonb_build_object('kind','execution-route','title','确认执行设备',
            'task_id',NEW.execution_route->>'task_id');
    ELSIF NEW.item_id IS NOT NULL THEN
        NEW.question_card := jsonb_build_object('kind','item-decision','title',NEW.content,
            'task_id',NEW.item_id,'activity_id',NEW.id);
        RETURN NEW;
    ELSIF coalesce(card->>'kind','') NOT IN ('worker-decision','group-bootstrap','project-relation','agent-approval') THEN
        RETURN NEW;
    END IF;
    SELECT user_id,bot_id,coalesce(NEW.turn_id,active_turn_id) INTO owner_id,pai,turn_key
        FROM bot_sessions WHERE id=NEW.session_id;
    task_key := card->>'task_id';
    IF card->>'kind'='worker-decision' AND NOT card ? 'workspace_action' THEN
        worker := card#>>'{worker_decision,worker_id}';
        SELECT task_id INTO task_key FROM workers WHERE user_id=owner_id AND id=worker AND session_id=NEW.session_id;
    ELSIF task_key IS NULL AND turn_key IS NOT NULL THEN
        SELECT CASE WHEN count(*)=1 THEN min(id) END INTO task_key FROM items
        WHERE user_id=owner_id AND session_id=NEW.session_id AND bot_id=pai AND source_turn_id=turn_key
            AND status IN ('doing','todo','needs-you','blocked');
    END IF;
    IF task_key IS NULL THEN
        IF card ? 'workspace_action' OR card->>'kind' IN ('project-relation','group-bootstrap','agent-approval','execution-route') THEN
            card := card || '{"decision_only":true}'::jsonb;
        END IF;
        task_key := replace(gen_random_uuid()::text,'-','');
        INSERT INTO items(user_id,id,bot_id,session_id,source_turn_id,title,status)
            VALUES(owner_id,task_key,pai,NEW.session_id,turn_key,left(coalesce(nullif(card->>'title',''),'待确认事项'),120),'doing');
        IF worker IS NOT NULL THEN
            UPDATE workers SET task_id=task_key WHERE user_id=owner_id AND id=worker AND session_id=NEW.session_id AND task_id IS NULL;
        END IF;
    END IF;
    NEW.question_card := card || jsonb_build_object('task_id',task_key,'activity_id',NEW.id);
    IF NEW.execution_route IS NOT NULL THEN
        NEW.execution_route := NEW.execution_route || jsonb_build_object('task_id',task_key,'activity_id',NEW.id);
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER bind_decision_activity BEFORE INSERT ON session_messages
    FOR EACH ROW EXECUTE FUNCTION bind_decision_activity();

CREATE FUNCTION publish_decision_activity() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE owner_id text; task_key text := NEW.question_card->>'task_id';
BEGIN
    IF task_key IS NULL OR NEW.question_card->>'kind' IN ('bot-collaboration','item-decision') THEN RETURN NEW; END IF;
    SELECT user_id INTO owner_id FROM bot_sessions WHERE id=NEW.session_id;
    UPDATE items SET updated_at=clock_timestamp(),
        status=CASE WHEN NEW.card_status IS NOT NULL AND NEW.question_card->>'decision_only'='true'
            AND (NEW.question_card->>'kind'<>'execution-route' OR NEW.card_status='canceled')
            AND NOT EXISTS(SELECT FROM session_messages m WHERE m.question_card->>'task_id'=task_key AND m.card_status IS NULL AND m.question_card->>'kind'<>'bot-collaboration')
            AND status='doing' AND NOT EXISTS(SELECT FROM workers WHERE task_id=task_key AND user_id=owner_id)
            AND NOT EXISTS(SELECT FROM bot_collaborations WHERE task_id=task_key AND user_id=owner_id)
            THEN CASE WHEN NEW.card_status IN ('confirmed','allowed') THEN 'done' ELSE 'canceled' END ELSE status END
        WHERE user_id=owner_id AND id=task_key;
    INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
        VALUES('question.updated',owner_id,'session',NEW.session_id,jsonb_build_object(
            'task_id',task_key,'activity_id',NEW.id,'status',coalesce(NEW.card_status,'needs-you')));
    IF NEW.question_card->>'kind'='agent-approval' THEN
        UPDATE bot_sessions SET needs_you=skiff_session_pending(id),updated_at=clock_timestamp()
            WHERE id=NEW.session_id;
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER publish_decision_activity AFTER INSERT OR UPDATE OF card_status ON session_messages
    FOR EACH ROW WHEN (NEW.question_card IS NOT NULL) EXECUTE FUNCTION publish_decision_activity();
