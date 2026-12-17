package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/server/eventbus"
	"github.com/antu58/paico/server/internal/connector"
	"github.com/antu58/paico/server/internal/region"
	"github.com/lib/pq"
)

//go:embed migrations/*.sql
var migrations embed.FS

type app struct {
	cloudPolicy                                        atomic.Pointer[cloudModelPolicy]
	workspaceCLI                                       workspaceCLICache
	completedLogins                                    sync.Map
	db                                                 *sql.DB
	leases                                             storageLeases
	cloudUploadURL                                     string
	platformSkillMu                                    sync.Mutex
	root, issuer, gatewayIP, runtimeURL, runtimeSecret string
	nodesMu, callsMu                                   sync.Mutex
	fileLocks, reportLocks, toolLocks                  accountLocks
	cliSettingsLocks                                   accountLocks
	measureFiles                                       func(context.Context, string) (int64, error)
	preferences                                        preferenceQueue
	nodes                                              map[string]*nodeConn
	calls                                              map[string]callContext
	runtimeRequests                                    sync.Map // *runtimeRequestHandle -> user ID
	approvals                                          sync.Map // activity ID -> live engine decision channel
	imOnce                                             sync.Once
	imQueue                                            *imDispatcher
	managerOnce                                        sync.Once
	connectorManager                                   *connector.Manager
	connectorHTTP                                      connectorHTTPOptions
	cloudAgentsMu                                      sync.RWMutex
	cloudAgentSyncMu                                   sync.RWMutex
	cloudAgentRefreshMu                                sync.Mutex
	cloudAgents                                        cloudAgentSnapshot
	chatDefaults                                       platformChatDefaults
	registerMu                                         sync.Mutex
	deviceTickets                                      map[string]deviceTicket
	avatars                                            *avatarStore
	attachmentIdentity                                 attachmentIdentity
	userAvatarIdentity                                 attachmentIdentity
	userAvatarDirectoryIdentity                        attachmentIdentity
	userAvatarCache                                    userAvatarLRU
	transferMu                                         sync.Mutex
	transferEntries                                    map[string]transferEntry
	presenceMu                                         sync.Mutex
	browserEntries                                     map[string]browserPresence
	liveBus                                            eventbus.Bus
	chatStreams                                        chatStreamRegistry
	foregroundOnce                                     sync.Once
	foregroundQueue                                    *foregroundDispatcher
	collaborationOnce                                  sync.Once
	collaborationQueue                                 *collaborationDispatcher
	scheduleOnce                                       sync.Once
	scheduleQueue                                      *scheduleDispatcher
	webhookOnce                                        sync.Once
	webhookQueue                                       *webhookDispatcher
	memorySaves                                        memorySaveQueue
}
type contextKey struct{}
type actor struct {
	Subject, UserID string
	Expires         time.Time
}
type callContext struct {
	IngressID, TrustMode           string
	handoff                        chan<- struct{}
	historyAudience                string // Trusted projection chosen before this turn's first call.
	Tools                          *toolFacts
	Actor                          actor
	Bot, Permission, Project       string
	Session, Turn, SourceMessageID string
	ScheduleOccurrence             string
	TaskID                         string
	SourceTaskID                   string // Immutable task attached to a trusted continuation.
	Until                          time.Time
	Scheduled                      bool
	Collaboration                  bool
	IM                             bool
	External                       bool
	Webhook                        webhookTurn
	RootOrigin, WorkspaceWriteMode string
	ChatEngine                     string
	AllowOwnerWorkerMemorySave     bool
	AdmittedMemoryReceipt          bool
	MemorySourceSession            string
	MemoryTitleSessions            map[string]bool
	MemorySaveResult               *memorySaveResult
	ReceiptSaveOnly                bool
	UpkeepBaselineFacts            int
	UpkeepGuard                    *upkeepMemoryGuard
}
type input map[string]json.RawMessage

func (i input) str(k string) string {
	var x string
	_ = json.Unmarshal(i[k], &x)
	return strings.TrimSpace(x)
}
func (i input) raw(k string) string { var x string; _ = json.Unmarshal(i[k], &x); return x }
func (i input) yes(k string) bool   { var x bool; _ = json.Unmarshal(i[k], &x); return x }
func (i input) def(k, d string) string {
	if x := i.str(k); x != "" {
		return x
	}
	return d
}
func (i input) nullable(k string) any {
	if x := i.str(k); x != "" {
		return x
	}
	return nil
}
func readInput(w http.ResponseWriter, r *http.Request) input {
	return readInputLimit(w, r, 2<<20)
}
func readInputLimit(w http.ResponseWriter, r *http.Request, limit int64) input {
	var i input
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	if err := d.Decode(&i); err != nil || i == nil {
		fail(400, "invalid JSON object")
	}
	if d.Decode(new(any)) != io.EOF {
		fail(400, "unexpected trailing JSON")
	}
	return i
}

type apiError struct {
	status  int
	message string
}

func fail(s int, m string) { panic(apiError{s, m}) }
func must(err error) {
	if err != nil {
		panic(err)
	}
}
func require(ok bool, status int, msg string) {
	if !ok {
		fail(status, msg)
	}
}
func jsonOut(w http.ResponseWriter, status int, v any) {
	if status >= 400 && w.Header().Get("Content-Language") != "" {
		localizeFailure(w, status, v)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func recoverHTTP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Language", region.Negotiate(r.Header.Values("Accept-Language"), ""))
		defer func() {
			if v := recover(); v != nil {
				switch e := v.(type) {
				case quotaExceeded:
					quotaErrorResponse(w, e)
				case sessionEngineUnavailable:
					if e.engine == "cli_login" {
						jsonOut(w, 409, map[string]string{"code": "CLOUD_AGENT_SETUP_REQUIRED", "error": setupRequired})
						return
					}
					jsonOut(w, 409, map[string]string{"code": "SESSION_ENGINE_UNAVAILABLE", "error": e.Error()})
				case executionRouteError:
					jsonOut(w, 409, map[string]any{"error": e.route.Message, "code": strings.ToUpper(e.route.Status), "execution_route": e.route})
				case versionConflict:
					jsonOut(w, 409, map[string]any{"code": "VERSION_CONFLICT", "error": "stale " + e.field, e.field: e.current, "current_" + e.field: e.current})
				case apiError:
					jsonOut(w, e.status, map[string]string{"error": e.message})
				case *pq.Error:
					if strings.HasPrefix(string(e.Code), "23") {
						jsonOut(w, 409, map[string]string{"error": "conflicting or missing relationship"})
					} else if strings.HasPrefix(string(e.Code), "22") {
						jsonOut(w, 400, map[string]string{"error": "invalid field"})
					} else {
						log.Printf("database error SQLSTATE %s", e.Code)
						jsonOut(w, 500, map[string]string{"error": "database error"})
					}
				default:
					if errors.Is(asError(v), sql.ErrNoRows) {
						jsonOut(w, 404, map[string]string{"error": "not found"})
					} else {
						log.Printf("request error: %T", v)
						jsonOut(w, 500, map[string]string{"error": "internal error"})
					}
				}
			}
		}()
		next.ServeHTTP(w, r)
	})
}
func asError(v any) error {
	if e, ok := v.(error); ok {
		return e
	}
	return nil
}
func id() string {
	b := make([]byte, 16)
	_, err := rand.Read(b)
	must(err)
	return hex.EncodeToString(b)
}
func digest(s string) string { b := sha256.Sum256([]byte(s)); return hex.EncodeToString(b[:]) }
func mustJSON(v any) []byte  { b, err := json.Marshal(v); must(err); return b }

var validID = regexp.MustCompile("^[a-f0-9]{32}$")
var validNode = regexp.MustCompile("^[A-Za-z0-9_-]{1,64}$")

func safeID(s string) string { require(validID.MatchString(s), 400, "invalid ID"); return s }
func required(s string) string {
	require(s != "" && len(s) <= 512, 400, "required field missing or too long")
	return s
}
func env(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func botRuntimeConfig() (url, secret string) {
	return env("BOT_RUNTIME_URL", "http://skiff-bot-runtime:8090"), os.Getenv("BOT_RUNTIME_SECRET")
}

type querier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func one(ctx context.Context, q querier, query string, args ...any) json.RawMessage {
	var data []byte
	must(q.QueryRowContext(ctx, "SELECT row_to_json(x) FROM ("+query+") x", args...).Scan(&data))
	return data
}
func many(ctx context.Context, q querier, query string, args ...any) json.RawMessage {
	var data []byte
	must(q.QueryRowContext(ctx, "SELECT COALESCE(json_agg(x),'[]') FROM ("+query+") x", args...).Scan(&data))
	return data
}
func exists(ctx context.Context, q querier, query string, args ...any) bool {
	var ok bool
	must(q.QueryRowContext(ctx, "SELECT EXISTS ("+query+")", args...).Scan(&ok))
	return ok
}
func exec(ctx context.Context, q querier, query string, args ...any) {
	_, err := q.ExecContext(ctx, query, args...)
	must(err)
}
func changed(ctx context.Context, q querier, query string, args ...any) {
	res, err := q.ExecContext(ctx, query, args...)
	must(err)
	n, err := res.RowsAffected()
	must(err)
	require(n > 0, 404, "not found")
}

// Storage projections are staged and can be restored when a DB transaction
// fails. Hooks run before rollback, while the transaction's user lock is held.
var transactionCommitHooks sync.Map // *sql.Tx -> []func()

func onTransactionCommit(t *sql.Tx, fn func()) {
	hooks, _ := transactionCommitHooks.Load(t)
	var all []func()
	if hooks != nil {
		all = hooks.([]func())
	}
	transactionCommitHooks.Store(t, append(all, fn))
}

var transactionRollbackHooks sync.Map // *sql.Tx -> []func()
func onTransactionRollback(t *sql.Tx, fn func()) {
	hooks, _ := transactionRollbackHooks.Load(t)
	var all []func()
	if hooks != nil {
		all = hooks.([]func())
	}
	transactionRollbackHooks.Store(t, append(all, fn))
}

type transactionBeginner interface {
	BeginTx(context.Context, *sql.TxOptions) (*sql.Tx, error)
}

func tx(ctx context.Context, db transactionBeginner, fn func(*sql.Tx)) {
	runTransaction(ctx, db, fn, (*sql.Tx).Commit)
}

// Memory writers register a durable event ID before committing. A transport
// error after COMMIT does not establish that PostgreSQL rolled back.
var transactionVerifiers sync.Map // *sql.Tx -> func() (bool,error)

func runTransaction(ctx context.Context, db transactionBeginner, fn func(*sql.Tx), commit func(*sql.Tx) error) {
	t, err := db.BeginTx(ctx, nil)
	must(err)
	committed, unknown := false, false
	defer func() {
		transactionVerifiers.Delete(t)
		afterCommit, _ := transactionCommitHooks.LoadAndDelete(t)
		hooks, _ := transactionRollbackHooks.LoadAndDelete(t)
		if !committed && !unknown && hooks != nil {
			all := hooks.([]func())
			for i := len(all) - 1; i >= 0; i-- {
				all[i]()
			}
		}
		_ = t.Rollback()
		if committed && afterCommit != nil {
			for _, fn := range afterCommit.([]func()) {
				fn()
			}
		}
	}()
	fn(t)
	if err := commit(t); err != nil {
		if check, ok := transactionVerifiers.Load(t); ok {
			unknown = true
			confirmed, verifyErr := check.(func() (bool, error))()
			if verifyErr != nil {
				log.Printf("memory commit unconfirmed, preserving files: %T", verifyErr)
				panic(err)
			}
			unknown = false
			if confirmed {
				committed = true
				return
			}
		}
		panic(err)
	}
	committed = true
}

// Serialize authorization-changing operations and dispatch per user.
func userLock(ctx context.Context, t *sql.Tx, userID string) {
	exec(ctx, t, "SELECT pg_advisory_xact_lock(hashtextextended($1,1))", userID)
}
func migrate(db *sql.DB) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	t, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer t.Rollback()
	if _, err = t.ExecContext(ctx, "SELECT pg_advisory_xact_lock(4075139); CREATE TABLE IF NOT EXISTS schema_migrations(version text PRIMARY KEY, checksum text NOT NULL)"); err != nil {
		return err
	}
	files, err := migrations.ReadDir("migrations")
	if err != nil {
		return err
	}
	for _, f := range files {
		b, e := migrations.ReadFile("migrations/" + f.Name())
		if e != nil {
			return e
		}
		var sum string
		e = t.QueryRowContext(ctx, "SELECT checksum FROM schema_migrations WHERE version=$1", f.Name()).Scan(&sum)
		if e == nil {
			if sum != digest(string(b)) {
				return fmt.Errorf("migration changed: %s", f.Name())
			}
			continue
		}
		if e != sql.ErrNoRows {
			return e
		}
		if _, e = t.ExecContext(ctx, string(b)); e != nil {
			return fmt.Errorf("%s: %w", f.Name(), e)
		}
		if _, e = t.ExecContext(ctx, "INSERT INTO schema_migrations VALUES($1,$2)", f.Name(), digest(string(b))); e != nil {
			return e
		}
	}
	return t.Commit()
}
func (a *app) initUser(ctx context.Context, sub string, firstRequest ...http.Header) string {
	user, _ := a.account(ctx, sub, firstRequest...)
	return user
}
func (a *app) account(ctx context.Context, sub string, firstRequest ...http.Header) (string, string) {
	var preferred string
	// New cloud computers inherit the same committed platform snapshot as
	// existing users, even during a concurrent administrator change.
	a.cloudAgentSyncMu.RLock()
	defer a.cloudAgentSyncMu.RUnlock()
	created := false
	var user string
	tx(ctx, a.db, func(t *sql.Tx) {
		exec(ctx, t, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", sub)
		var active bool
		err := t.QueryRowContext(ctx, `SELECT u.id,u.deleted_at IS NULL,coalesce(p.preferred_locale,'') FROM users u LEFT JOIN user_profiles p ON p.user_id=u.id WHERE u.subject=$1`, sub).Scan(&user, &active, &preferred)
		if err == sql.ErrNoRows {
			created = true
			user = id()
			exec(ctx, t, "INSERT INTO users(id,subject) VALUES($1,$2)", user, sub)
		} else {
			must(err)
			require(active, 403, "user access revoked")
			return
		}
		var headers http.Header
		if len(firstRequest) == 1 {
			headers = firstRequest[0]
		}
		chinese := onboardingChinese(headers.Values("Accept-Language"))
		profile := newAccountProfile(chinese)
		exec(ctx, t, "INSERT INTO agent_nodes(user_id,id,owner_subject,name,online,device_type) VALUES($1,'cloud',$2,$3,false,'cloud') ON CONFLICT DO NOTHING", user, sub, profile.cloud)
		rootID := id()
		defaults := a.platformChatDefaults()
		avatar := a.avatarAsset(ellaAvatarID)
		exec(ctx, t, "INSERT INTO bots(user_id,id,name,persona,kind,role_type,avatar,avatar_file_id,avatar_filename,summary,chat_engine,chat_model,chat_thinking) VALUES($1,$2,$3,$4,'secretary','secretary',$5,$6,$7,$8,$9,$10,$11)", user, rootID, profile.name, profile.persona, avatar.ID, avatar.FileID, avatar.Filename, profile.summary, defaults.Engine, defaults.Model, defaults.Thinking)
		exec(ctx, t, `INSERT INTO bot_event_subscriptions(id,user_id,bot_id,event_type,filters) VALUES($1,$2,$3,'device.joined','{"device_types":["desktop"]}'::jsonb)`, id(), user, rootID)
		title, message := welcomeCopy(chinese, protocol.ClientHint(headers))
		session := a.createChatSession(ctx, t, actor{UserID: user, Subject: sub}, rootID, title)
		exec(ctx, t, "INSERT INTO session_messages(id,session_id,role,content) VALUES($1,$2,'assistant',$3)", welcomeMessageID(user), session, message)
		exec(ctx, t, "UPDATE bot_sessions SET unread_count=1,has_unread=true,last_message_preview=$2 WHERE id=$1", session, textPreview(message, 160))
		lang := region.Negotiate(headers.Values("Accept-Language"), "")
		a.initBuiltin(context.WithValue(ctx, languageKey{}, lang), t, user)
		a.checkStorage(ctx, t, user, botFileBytes(profile.name, profile.persona, "", profile.summary), true)
		a.ensureBotFiles(user, rootID, profile.name, profile.persona, "", profile.summary)
	})
	if created {
		a.reportBotFiles(ctx, user)
	}
	return user, preferred
}
func (a *app) auth(op string, handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		h := func(k string) string {
			v := r.Header.Values(k)
			if len(v) != 1 {
				return ""
			}
			return v[0]
		}
		require(host == a.gatewayIP && h("X-Gateway-Service") == "skiff" && h("X-Gateway-Operation-ID") == op && h("X-Gateway-Authenticated") == "true" && h("X-Gateway-Context-Version") == "1" && h("X-Gateway-Principal-Type") == "user", 401, "trusted gateway user required")
		subject := h("X-User-Subject")
		expires, err := time.Parse(time.RFC3339Nano, h("X-User-Token-Expires-At"))
		require(subject != "" && h("X-Gateway-Issuer") == a.issuer && err == nil && expires.After(time.Now()), 401, "invalid or expired user")
		user, preferred := a.account(r.Context(), subject, r.Header)
		lang := region.Negotiate(r.Header.Values("Accept-Language"), preferred)
		w.Header().Set("Content-Language", lang)
		ctx := context.WithValue(r.Context(), languageKey{}, lang)
		handler(w, r.WithContext(context.WithValue(ctx, contextKey{}, actor{subject, user, expires})))
	}
}
func who(r *http.Request) actor { return r.Context().Value(contextKey{}).(actor) }
func (a *app) owner(ctx context.Context, q querier, p actor) bool {
	return exists(ctx, q, "SELECT 1 FROM users WHERE id=$1 AND subject=$2 AND deleted_at IS NULL", p.UserID, p.Subject)
}
func (a *app) requireOwner(r *http.Request) {
	require(a.owner(r.Context(), a.db, who(r)), 403, "user access denied")
}
func (a *app) projectAccess(ctx context.Context, q querier, p actor, project, bot string) bool {
	return exists(ctx, q, `SELECT 1 FROM projects x WHERE x.user_id=$1 AND x.id=$2 AND ($3='' OR EXISTS(SELECT 1 FROM bots b WHERE b.user_id=x.user_id AND b.id=$3 AND b.deleted_at IS NULL AND (b.kind='secretary' OR EXISTS(SELECT 1 FROM project_bots pb WHERE (pb.user_id,pb.project_id,pb.bot_id)=(x.user_id,x.id,b.id)) OR EXISTS(SELECT 1 FROM project_group_bots gb WHERE (gb.user_id,gb.group_id,gb.bot_id)=(x.user_id,x.group_id,b.id)))))`, p.UserID, project, bot)
}
func (a *app) botAccess(ctx context.Context, q querier, p actor, bot string) bool {
	return exists(ctx, q, "SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL", p.UserID, bot)
}

type route struct {
	Method, Path, Op string
	Handler          http.HandlerFunc
}

func (a *app) routes() []route {
	var all []route
	add := func(method, path, op string, h http.HandlerFunc) { all = append(all, route{method, path, op, h}) }
	add("GET", "/api/v1/me/memory-upkeep", "getMemoryUpkeep", a.memoryUpkeepSettings)
	add("PATCH", "/api/v1/me/memory-upkeep", "updateMemoryUpkeep", a.memoryUpkeepSettings)
	add("GET", "/api/v1/search", "searchWorkspace", a.searchWorkspace)
	add("GET", "/api/v1/chat-resources", "listChatResources", a.chatResources)
	add("PATCH", "/api/v1/bots/{id}/chat-defaults", "updateBotChatDefaults", a.botChatDefaults)
	add("GET", "/api/v1/collaborations", "listCollaborations", a.listCollaborations)
	add("POST", "/api/v1/collaborations/{id}/cancel", "cancelCollaboration", a.cancelCollaborationHTTP)
	add("GET", "/api/v1/bots/{id}/event-subscriptions", "listEventSubscriptions", a.eventSubscriptionsHTTP)
	add("POST", "/api/v1/bots/{id}/event-subscriptions", "createEventSubscription", a.eventSubscriptionsHTTP)
	add("PATCH", "/api/v1/bots/{id}/event-subscriptions/{subscriptionId}", "updateEventSubscription", a.eventSubscriptionsHTTP)
	add("DELETE", "/api/v1/bots/{id}/event-subscriptions/{subscriptionId}", "deleteEventSubscription", a.eventSubscriptionsHTTP)
	add("GET", "/api/v1/bots/{id}/sessions", "listChatSessions", a.chatSessions)
	add("POST", "/api/v1/bots/{id}/sessions", "createChatSession", a.chatSessions)
	add("GET", "/api/v1/sessions/{id}/messages", "listChatSessionMessages", a.chatSessionMessages)
	add("POST", "/api/v1/sessions/{id}/retry", "retryChatSession", a.retryChatSession)
	add("POST", "/api/v1/sessions/{id}/stop", "stopChatSession", a.stopChatSession)
	add("DELETE", "/api/v1/sessions/{id}/queue/{messageId}", "cancelQueuedMessage", a.cancelQueuedMessage)
	add("POST", "/api/v1/sessions/{id}/queue/{messageId}/interrupt", "interruptWithQueuedMessage", a.interruptWithQueuedMessage)
	add("POST", "/api/v1/sessions/{id}/close", "closeChatSession", a.closeChatSession)
	add("POST", "/api/v1/sessions/{id}/read", "readChatSession", a.readChatSession)
	add("DELETE", "/api/v1/sessions/{id}", "deleteChatSession", a.deleteChatSession)
	add("PATCH", "/api/v1/sessions/{id}/state", "updateChatSession", a.updateChatSession)
	add("POST", "/api/v1/bots/{id}/chat", "plainChat", a.plainChat)
	add("GET", "/api/me", "me", a.me)
	base := "/api/v1"
	add("PATCH", base+"/account/upload-target", "updateUploadTarget", a.updateUploadTarget)
	add("POST", base+"/cloud/uploads", "uploadCloudFile", a.uploadCloudFile)
	add("GET", base+"/me/profile", "getUserProfile", a.getUserProfile)
	add("PATCH", base+"/me/profile", "updateUserProfile", a.updateUserProfile)
	add("PUT", base+"/me/avatar", "putUserAvatar", a.putUserAvatar)
	add("DELETE", base+"/me/avatar", "deleteUserAvatar", a.deleteUserAvatar)
	add("GET", base+"/users/{userId}/avatar/{sha256}", "readUserAvatar", a.userAvatarContent)
	add("HEAD", base+"/users/{userId}/avatar/{sha256}", "headUserAvatar", a.userAvatarContent)
	add("GET", base+"/cloud/agents", "listUserCloudAgents", a.userCloudAPI)
	add("POST", base+"/cloud/agents/{engine}/login/start", "startCloudLogin", a.userCloudAPI)
	add("GET", base+"/cloud/agents/login/{session_id}", "getCloudLogin", a.userCloudAPI)
	add("POST", base+"/cloud/agents/login/{session_id}/callback", "submitCloudLogin", a.userCloudAPI)
	add("POST", base+"/cloud/agents/login/{session_id}/cancel", "cancelCloudLogin", a.userCloudAPI)
	add("DELETE", base+"/cloud/agents/{engine}", "deleteUserCloudAgent", a.userCloudAPI)
	add("PATCH", base+"/cloud/preferences", "updateCloudPreferences", a.userCloudAPI)
	add("GET", base+"/workspace", "workspaceSnapshot", a.workspaceSnapshot)
	add("GET", base+"/workspace/delta", "workspaceDelta", a.workspaceDelta)
	add("GET", base+"/workspace/streams", "workspaceStreams", a.workspaceStreams)
	add("GET", base+"/bots/{id}/webhooks", "listBotWebhooks", a.listBotWebhooks)
	add("POST", base+"/bots/{id}/webhooks", "createBotWebhook", a.createBotWebhook)
	add("PATCH", base+"/bots/{id}/webhooks/{webhookId}", "updateBotWebhook", a.updateBotWebhook)
	add("POST", base+"/bots/{id}/webhooks/{webhookId}/rotate-secret", "rotateBotWebhookSecret", a.rotateBotWebhookSecret)
	add("POST", base+"/bots/{id}/webhooks/{webhookId}/test", "testBotWebhook", a.testBotWebhook)
	add("DELETE", base+"/bots/{id}/webhooks/{webhookId}", "deleteBotWebhook", a.deleteBotWebhook)
	add("POST", base+"/webhooks/inbound/{publicId}", "receiveBotWebhook", a.receiveBotWebhook)
	add("GET", base+"/schedules", "listSchedules", a.listSchedules)
	add("PATCH", base+"/schedules/{id}", "updateSchedule", a.patchScheduleHTTP)
	add("POST", base+"/schedules/{id}/run", "runSchedule", a.runScheduleHTTP)
	add("DELETE", base+"/schedules/{id}", "deleteSchedule", a.deleteScheduleHTTP)
	add("GET", base+"/notifications", "listNotifications", a.listNotifications)
	add("POST", base+"/notifications/visibility", "reportVisibility", a.reportVisibility)
	add("POST", base+"/notifications/{id}/retry", "retryNotification", a.retryNotification)
	add("POST", base+"/notifications/{id}/dismiss", "dismissNotification", a.dismissNotification)
	add("POST", base+"/attachments", "uploadAttachment", a.uploadAttachment)
	add("DELETE", base+"/attachments/{id}", "deleteAttachment", a.deleteAttachment)
	add("GET", base+"/attachments/{id}/content", "readAttachment", a.attachmentContent)
	add("GET", base+"/recommended-skills", "listRecommendedSkills", a.listRecommendedSkills)
	add("GET", base+"/recommended-skills/{id}", "getRecommendedSkill", a.getRecommendedSkill)
	add("POST", base+"/recommended-skills/{id}/install", "installRecommendedSkill", a.installRecommendedSkill)
	for _, table := range []string{"projects", "bots", "skills", "items", "connectors"} {
		t := table
		path := base + "/" + strings.ReplaceAll(t, "_", "-")
		if t != "items" && t != "connectors" {
			add("GET", path, "list_"+t, func(w http.ResponseWriter, r *http.Request) { a.list(w, r, t) })
			add("GET", path+"/{id}", "get_"+t, func(w http.ResponseWriter, r *http.Request) { a.get(w, r, t) })
		}
		add("POST", path, "create_"+t, func(w http.ResponseWriter, r *http.Request) { a.create(w, r, t) })
		if t != "connectors" {
			add("PATCH", path+"/{id}", "update_"+t, func(w http.ResponseWriter, r *http.Request) { a.update(w, r, t) })
		}
		add("DELETE", path+"/{id}", "delete_"+t, func(w http.ResponseWriter, r *http.Request) { a.remove(w, r, t) })
	}
	add("POST", base+"/tasks", "createTask", a.createOwnerTask)
	add("POST", base+"/sessions/{id}/approvals/{approval}", "answerApproval", a.answerApproval)
	add("GET", base+"/tasks", "listTasks", a.listTasks)
	add("GET", base+"/projects/{id}/tasks", "listProjectTasks", a.listTasks)
	add("POST", base+"/projects/{id}/tasks", "createProjectTask", a.createOwnerTask)
	add("POST", base+"/tasks/{id}/start", "startTask", func(w http.ResponseWriter, r *http.Request) { a.taskHTTP(w, r, "start") })
	add("PATCH", base+"/tasks/{id}", "updateTask", func(w http.ResponseWriter, r *http.Request) { a.taskHTTP(w, r, "") })
	add("POST", base+"/tasks/{id}/complete", "completeTask", func(w http.ResponseWriter, r *http.Request) { a.taskHTTP(w, r, "done") })
	add("POST", base+"/tasks/{id}/cancel", "cancelTask", func(w http.ResponseWriter, r *http.Request) { a.taskHTTP(w, r, "canceled") })
	add("POST", base+"/tasks/{id}/reopen", "reopenTask", func(w http.ResponseWriter, r *http.Request) { a.taskHTTP(w, r, "reopen") })
	add("GET", base+"/projects/{id}/active-tasks", "listProjectActiveTasks", a.listProjectActiveTasks)
	add("GET", base+"/projects/{id}/nodes", "listProjectNodes", a.projectNodes)
	add("PATCH", base+"/projects/{id}/nodes/{nodeId}", "updateProjectNodeRelation", a.projectNodes)
	add("POST", base+"/projects/{id}/nodes", "addProjectNode", a.projectNodes)
	add("DELETE", base+"/projects/{id}/nodes/{nodeId}", "removeProjectNode", a.projectNodes)
	add("POST", base+"/projects/bootstrap", "bootstrapProject", a.bootstrapHTTP)
	add("POST", base+"/sessions/{id}/question", "answerQuestion", a.answerQuestion)
	add("POST", base+"/sessions/{id}/project-relation", "answerProjectRelation", a.answerProjectRelation)
	add("GET", base+"/bots/{id}/collaborators", "lookupBots", a.collaborators)
	add("GET", base+"/bots/{id}/execution-route", "resolveExecutionRoute", a.executionRouteHTTP)
	add("POST", base+"/sessions/{id}/execution", "confirmExecution", a.confirmExecution)
	add("POST", base+"/sessions/{id}/worker-decision", "answerWorkerDecision", a.answerWorkerDecision)
	add("POST", base+"/sessions/{id}/workspace-action", "answerWorkspaceAction", a.answerWorkspaceActionHTTP)
	add("GET", base+"/project-groups", "listProjectGroups", a.projectGroups)
	add("POST", base+"/project-groups", "createProjectGroup", a.projectGroups)
	add("GET", base+"/project-groups/{id}", "getProjectGroup", a.projectGroups)
	add("PATCH", base+"/project-groups/{id}", "updateProjectGroup", a.projectGroups)
	add("DELETE", base+"/project-groups/{id}", "deleteProjectGroup", a.projectGroups)
	add("POST", base+"/project-groups/bootstrap", "bootstrapProjectGroup", a.groupBootstrapHTTP)
	add("POST", base+"/sessions/{id}/group-question", "answerGroupQuestion", a.answerGroup)
	add("GET", base+"/bot-avatars", "listBotAvatars", a.avatarPool)
	add("POST", base+"/bot-avatar-files/{id}/download", "downloadBotAvatar", a.avatarDownload)
	add("GET", base+"/bot-avatar-content/{id}", "readBotAvatar", a.avatarContent)
	add("DELETE", base+"/bot-avatar-files/{id}", "protectBotAvatar", a.protectedAvatar)
	add("DELETE", base+"/bot-avatars/{id}", "protectAvatarPreset", a.protectedAvatar)
	add("GET", base+"/nodes/{nodeId}/agents", "listNodeAgents", a.nodeAgents)
	add("POST", base+"/nodes/{nodeId}/agents", "createNodeAgent", a.nodeAgents)
	add("GET", base+"/nodes/{nodeId}/tools", "listDeviceTools", a.deviceToolsAPI)
	add("POST", base+"/nodes/{nodeId}/tools/{tool}/login/start", "startDeviceToolLogin", a.deviceToolsAPI)
	add("GET", base+"/nodes/{nodeId}/tools/login/{session_id}", "getDeviceToolLogin", a.deviceToolsAPI)
	add("POST", base+"/nodes/{nodeId}/tools/login/{session_id}/callback", "submitDeviceToolLogin", a.deviceToolsAPI)
	add("POST", base+"/nodes/{nodeId}/tools/login/{session_id}/cancel", "cancelDeviceToolLogin", a.deviceToolsAPI)
	add("DELETE", base+"/nodes/{nodeId}/tools/{tool}", "logoutDeviceTool", a.deviceToolsAPI)
	add("POST", base+"/nodes/{nodeId}/probe-agents", "probeNodeAgents", a.probeNodeAgents)
	add("PATCH", base+"/nodes/{nodeId}/agents/{agentId}", "updateNodeAgent", a.nodeAgents)
	add("DELETE", base+"/nodes/{nodeId}/agents/{agentId}", "deleteNodeAgent", a.nodeAgents)
	add("GET", base+"/nodes/{nodeId}/agents/{agentId}/reset-credits", "readCodexResetCredits", a.codexResetCredits)
	add("POST", base+"/nodes/{nodeId}/agents/{agentId}/reset-credits/consume", "consumeCodexResetCredit", a.codexResetCredits)
	add("DELETE", base+"/nodes/{nodeId}", "deleteNode", a.deleteNode)
	add("PATCH", base+"/nodes/{nodeId}", "updateNode", a.updateNode)
	add("GET", base+"/bots/{id}/memory", "getMemory", a.memory)
	add("POST", base+"/bots/{id}/memory", "appendMemory", a.memory)
	add("PUT", base+"/bots/{id}/memory", "replaceMemory", a.memory)
	add("GET", base+"/bots/{id}/skills", "listBotSkills", a.botSkills)
	add("GET", base+"/skills/{id}/versions", "listSkillVersions", a.skillVersions)
	add("GET", base+"/skills/{id}/versions/{version}", "getSkillVersion", a.skillVersions)
	add("GET", base+"/skills/{id}/references", "readSkillReference", a.readSkillReference)
	add("POST", base+"/bots/{id}/skills", "mountSkill", a.botSkills)
	add("DELETE", base+"/bots/{id}/skills/{skill}", "unmountSkill", a.botSkills)
	add("POST", base+"/bots/{id}/tool-chat", "chat", a.chat)
	add("POST", base+"/bots/{id}/workers", "dispatchWorker", a.dispatchHTTP)
	add("GET", base+"/workers", "listWorkers", a.workers)
	add("GET", base+"/workers/{id}", "getWorker", a.workers)
	add("POST", base+"/workers/{id}/cancel", "cancelWorker", a.cancelWorker)
	add("GET", base+"/workers/{id}/skills/{skill}/{version}", "downloadSkill", a.downloadSkill)
	add("GET", base+"/nodes", "listAgents", a.agents)
	add("GET", base+"/bots/{id}/connectors", "listBotConnectors", a.listBotConnectors)
	add("POST", base+"/bots/{id}/connectors", "createBotConnector", func(w http.ResponseWriter, r *http.Request) { a.saveConnector(w, r, true) })
	add("PATCH", base+"/bots/{id}/connectors/{connectorId}", "updateBotConnector", func(w http.ResponseWriter, r *http.Request) { a.saveConnector(w, r, false) })
	add("DELETE", base+"/bots/{id}/connectors/{connectorId}", "deleteBotConnector", a.deleteBotConnector)
	add("GET", base+"/bots/{id}/connectors/{connectorId}/status", "botConnectorStatus", a.connectorStatus)
	add("POST", base+"/bots/{id}/connectors/{connectorId}/test", "testBotConnector", a.testConnector)
	add("POST", base+"/bots/{id}/connectors/{connectorId}/rotate-secret", "rotateBotConnectorSecret", a.rotateWebhookConnector)
	add("GET", base+"/connectors/{id}/status", "connectorStatus", a.connectorStatus)
	add("GET", "/ws/node", "nodeSocket", a.nodeSocket)
	add("POST", "/api/v1/nodes/register-device", "registerDevice", a.registerDevice)
	add("POST", "/api/v1/nodes/{nodeId}/renew-connection", "renewNodeConnection", a.renewNodeConnection)
	add("GET", "/api/v1/transfers", "listTransfers", a.transfers)
	add("POST", "/api/v1/transfers", "createTransfer", a.transfers)
	add("GET", "/api/v1/transfers/{id}", "getTransfer", a.getTransfer)
	add("GET", "/api/v1/transfers/{id}/signals", "listTransferSignals", a.transferSignals)
	add("POST", "/api/v1/transfers/{id}/signals", "sendTransferSignal", a.transferSignals)
	add("POST", "/api/v1/transfers/{id}/fail", "failTransfer", a.cancelTransfer)
	add("POST", "/api/v1/nodes/{nodeId}/session-ticket", "issueDeviceTicket", a.issueDeviceTicket)
	add("GET", "/ws/terminal/{nodeId}", "terminalSocket", a.terminalSocket)
	add("GET", "/ws/desktop/{nodeId}", "desktopSocket", a.desktopSocket)
	return all
}
func (a *app) handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if a.db.PingContext(r.Context()) != nil || !a.avatarReady() {
			jsonOut(w, 503, map[string]bool{"ok": false})
			return
		}
		jsonOut(w, 200, map[string]bool{"ok": true})
	})
	for _, rt := range a.routes() {
		handler := a.auth(rt.Op, rt.Handler)
		if rt.Op == "readBotAvatar" || rt.Op == "protectBotAvatar" || rt.Op == "protectAvatarPreset" || rt.Op == "receiveBotWebhook" {
			handler = rt.Handler
		}
		if rt.Op == "terminalSocket" || rt.Op == "desktopSocket" {
			handler = a.sessionAuth(rt.Op, strings.TrimSuffix(rt.Op, "Socket"), rt.Handler)
		}
		if rt.Op == "nodeSocket" || rt.Op == "downloadSkill" {
			handler = a.nodeAuth(rt.Handler, handler)
		}
		m.HandleFunc(rt.Method+" "+rt.Path, handler)
	}
	m.HandleFunc("GET /internal/cloud-node/users", a.sharedUsers)
	m.HandleFunc("POST /internal/cloud-node/storage/{action}", a.nodeAuth(a.workerStorage, nil))
	m.HandleFunc("POST /internal/cloud-node/workers/{id}/admit", a.nodeAuth(a.admitCloudAgent, nil))
	m.HandleFunc("POST /internal/v1/approvals", a.requestApproval)
	m.HandleFunc("POST /internal/tools/{tool}", a.internalTool)
	m.HandleFunc("POST /internal/v1/device-tools/updated", a.runtimeToolsUpdated)
	m.HandleFunc("POST /internal/v1/cloud-storage/check", a.runtimeQuota)
	m.HandleFunc("POST /internal/v1/cloud-storage/lease", a.runtimeQuotaLease)
	m.HandleFunc("POST /internal/v1/cloud-storage/release", a.runtimeQuotaRelease)
	m.HandleFunc("POST /internal/v1/authorization/check", a.fileAuthorization)
	for _, rt := range a.adminRoutes() {
		m.HandleFunc(rt.Method+" "+rt.Path, a.adminAuth(rt.Method != "GET", rt.Handler))
	}
	if upstream := os.Getenv("PUSH_SERVICE_URL"); upstream != "" {
		m.Handle("/push/v1/admin/", a.pushAdminProxy(upstream))
	}
	return recoverHTTP(m)
}
func (a *app) contract() {
	type operation struct {
		Method   string `json:"method"`
		Path     string `json:"path_template"`
		ID       string `json:"operation_id"`
		Security any    `json:"security"`
	}
	var api, ws []operation
	sec := map[string]any{"alternatives": []any{map[string]any{"requirements": []any{map[string]any{"scheme": "oauth2", "type": "oauth2", "scopes": []string{"skiff.access"}}}}}}
	for _, rt := range a.routes() {
		op := operation{rt.Method, rt.Path, rt.Op, sec}
		if rt.Op == "readBotAvatar" || rt.Op == "protectBotAvatar" || rt.Op == "protectAvatarPreset" || rt.Op == "receiveBotWebhook" {
			op.Security = map[string]any{"alternatives": []any{map[string]any{"requirements": []any{}}}}
		}
		if rt.Op == "terminalSocket" || rt.Op == "desktopSocket" {
			// The application authenticates browser upgrades using a single-use
			// session ticket. Native clients may still present a bearer credential.
			op.Security = map[string]any{"alternatives": []any{
				map[string]any{"requirements": []any{map[string]any{"scheme": "oauth2", "type": "oauth2", "scopes": []string{"skiff.access"}}}},
				map[string]any{"requirements": []any{}},
			}}
		}
		if strings.HasPrefix(rt.Path, "/ws/") {
			ws = append(ws, op)
		} else {
			api = append(api, op)
		}
	}
	routes := []any{}
	for _, x := range []struct {
		prefix, service string
		ops             []operation
	}{{"/api", "skiff-server", api}, {"/ws", "skiff-server", ws}} {
		routes = append(routes, map[string]any{"service": "skiff", "hosts": []string{env("GATEWAY_HOST", "127.0.0.1")}, "path_prefix": x.prefix, "upstreams": []string{"http://" + x.service + ":8080"}, "resource_uri": env("IDENTITY_ISSUER", "http://127.0.0.1:28130") + "/api/skiff", "operations": x.ops, "allowed_upstream_dns_suffixes": []string{x.service}})
	}
	routes = append(routes, map[string]any{
		"service": "skiff", "hosts": []string{env("GATEWAY_HOST", "127.0.0.1")}, "path_prefix": "/notifications",
		"upstreams": []string{"http://skiff-notification:8080"}, "resource_uri": env("IDENTITY_ISSUER", "http://127.0.0.1:28130") + "/api/skiff",
		"operations":                    []operation{{"GET", "/notifications/stream", "streamWorkspaceEvents", sec}},
		"allowed_upstream_dns_suffixes": []string{"skiff-notification"},
	})
	// Device requests carry the existing Skiff resource token. The precise
	// operations allow the gateway to verify audience/scope and issuer.
	routes = append(routes, map[string]any{
		"service": "skiff-push-devices", "hosts": []string{env("GATEWAY_HOST", "127.0.0.1")}, "path_prefix": "/push", "strip_prefix": true,
		"upstreams": []string{"http://push-service:18311"}, "resource_uri": env("IDENTITY_ISSUER", "http://127.0.0.1:28130") + "/api/skiff",
		"operations": []operation{
			{"POST", "/push/v1/devices/register", "registerPushDevice", sec},
			{"POST", "/push/v1/devices/{deviceId}/heartbeat", "heartbeatPushDevice", sec},
			{"DELETE", "/push/v1/devices/{deviceId}", "unregisterPushDevice", sec},
		},
		"allowed_upstream_dns_suffixes": []string{"push-service"},
	})
	must(json.NewEncoder(os.Stdout).Encode(map[string]any{"version": 1, "gateway_group": "skiff-local", "business_routes": routes}))
}
func recoverWorkerState(db *sql.DB) error {
	return recoverWorkerStateContext(context.Background(), db)
}
func recoverWorkerStateContext(ctx context.Context, db *sql.DB) error {
	t, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer t.Rollback()
	if _, err = t.ExecContext(ctx, "UPDATE agent_nodes SET online=false WHERE online; UPDATE node_agents SET ready=false;"); err != nil {
		return err
	}
	rows, err := t.QueryContext(ctx, `UPDATE workers w SET status='failed',updated_at=now(),
 log_summary=CASE WHEN `+recoveryChinese+` THEN '服务重启，任务中断' ELSE 'Task interrupted by a service restart.' END
 FROM users u LEFT JOIN user_profiles p ON p.user_id=u.id
 WHERE w.user_id=u.id AND w.status IN ('queued','running') AND NOT EXISTS(SELECT 1 FROM worker_commands c WHERE (c.user_id,c.node_id,c.worker_id)=(w.user_id,w.node_id,w.id) AND c.command_type='worker_resume' AND c.started_at IS NULL) RETURNING w.user_id,w.id`, recoveryLocale())
	if err != nil {
		return err
	}
	var failed [][2]string
	for rows.Next() {
		var row [2]string
		if err = rows.Scan(&row[0], &row[1]); err != nil {
			rows.Close()
			return err
		}
		failed = append(failed, row)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	for _, row := range failed {
		syncWorker(ctx, t, row[0], row[1])
	}
	return t.Commit()
}

func main() {
	if err := region.Validate(); err != nil {
		log.Fatal(err)
	}
	runtimeURL, runtimeSecret := botRuntimeConfig()
	a := &app{root: env("BOT_WORKSPACES_DIR", env("WORKSPACE_ROOT", "/data/bot-workspaces")), issuer: os.Getenv("IDENTITY_ISSUER"), gatewayIP: os.Getenv("GATEWAY_IP"), runtimeURL: runtimeURL, runtimeSecret: runtimeSecret, nodes: map[string]*nodeConn{}, calls: map[string]callContext{}, avatars: newAvatarStore()}
	if len(os.Args) > 1 && os.Args[1] == "contract" {
		a.contract()
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "migrate" {
		db, err := sql.Open("postgres", os.Getenv("DATABASE_URL"))
		if err != nil {
			log.Fatal(err)
		}
		defer db.Close()
		if err = migrate(db); err != nil {
			log.Fatal(err)
		}
		return
	}
	if a.issuer == "" || net.ParseIP(a.gatewayIP) == nil || len(a.runtimeSecret) < 32 {
		log.Fatal("missing trusted gateway or runtime configuration")
	}
	db, err := sql.Open("postgres", os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	a.db = db
	defer db.Close()
	db.SetMaxOpenConns(20)
	db.SetMaxIdleConns(8)
	if err = migrate(db); err != nil {
		log.Fatal(err)
	}
	upkeepCtx, stopUpkeep := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopUpkeep()
	wait, err := time.ParseDuration(env("CORE_LOCK_WAIT", "30s"))
	if err != nil || wait <= 0 {
		log.Fatal("invalid CORE_LOCK_WAIT")
	}
	lockCtx, cancel := context.WithTimeout(upkeepCtx, wait)
	leader, err := acquireCoreLock(lockCtx, db)
	cancel()
	if err != nil {
		log.Fatalf("cannot acquire Core leadership: %v", err)
	}
	defer releaseCoreLock(leader)
	go monitorCoreLock(upkeepCtx, leader, stopUpkeep)
	a.initCloudStorage(upkeepCtx)
	a.loadPlatformChatDefaults(upkeepCtx)
	a.initRecommendedSkills(upkeepCtx)
	a.refreshCloudAgents(upkeepCtx, false, true)
	a.loadCloudPolicy(upkeepCtx)
	a.refreshBuiltinSkills(upkeepCtx)

	a.recoverAsyncDeletions(upkeepCtx)
	// In-flight HTTP turns cannot resume after a server restart. Confirmed
	// Workers are reconciled in the same recovery transaction.
	a.recoverChatTurns(upkeepCtx)
	tx(upkeepCtx, db, func(t *sql.Tx) { expireApprovals(upkeepCtx, t, "", "") })
	a.recoverMemorySaves(upkeepCtx)
	if err = recoverWorkerStateContext(upkeepCtx, db); err != nil {
		log.Fatal(err)
	}
	if _, err = db.ExecContext(upkeepCtx, "UPDATE device_session_audit SET closed_at=now() WHERE closed_at IS NULL"); err != nil {
		log.Fatal(err)
	}
	a.recoverDeletedSkills(upkeepCtx)
	a.recoverRunningSchedules(upkeepCtx)
	a.recoverWebhooks(upkeepCtx)
	if addr := os.Getenv("REDIS_ADDR"); addr != "" {
		a.liveBus = eventbus.Redis{Addr: addr, Password: os.Getenv("REDIS_PASSWORD")}
		go eventbus.RunOutbox(upkeepCtx, db, a.liveBus)
		go a.runBrowserPresence(upkeepCtx)
	} else {
		log.Print("REDIS_ADDR not configured; committed workspace events remain in outbox")
	}
	a.recoverIMTurns(upkeepCtx)
	a.recoverCollaborationTurns(upkeepCtx)
	go a.webhookDispatcher().run(upkeepCtx)
	go a.scheduler().run(upkeepCtx)

	// Drain only requests accepted by a pre-upgrade Core. New calls never queue.
	stopMemorySaves := func() {}
	if exists(upkeepCtx, a.db, "SELECT 1 FROM bot_memory_save_requests WHERE status IN ('queued','processing')") {
		stopMemorySaves = a.startMemorySaves(upkeepCtx)
	}
	upkeepDone := make(chan struct{})
	go func() { defer close(upkeepDone); a.runMemoryUpkeep(upkeepCtx) }()
	go a.imManager().Run(upkeepCtx)
	go a.imDispatcher().run(upkeepCtx)
	go a.runConnectorWebhooks(upkeepCtx)
	go a.runAvatarSeed()
	go a.runUserAvatarCleanup(upkeepCtx)
	go a.runDeletedUserAvatarReconciliation(upkeepCtx)
	go a.collaborationDispatcher().run(upkeepCtx)
	go a.foregroundDispatcher().run(upkeepCtx)
	if os.Getenv("EVENT_NATS_URL") != "" {
		stopEvents, err := a.startEventPlatform(upkeepCtx)
		if err != nil {
			log.Fatal(err)
		}
		defer stopEvents()
	} else {
		go a.runDomainEvents(upkeepCtx)
	}
	go a.expireMobileNodes()
	go a.runWorkspaceChangePruning(upkeepCtx)
	go a.expireTransfers()
	go a.runCloudAgents(upkeepCtx)
	if err := checkCoreLock(upkeepCtx, leader); err != nil {
		log.Fatal(err)
	}
	handler := a.handler()
	server := &http.Server{Addr: env("LISTEN_ADDR", ":8080"), Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if upkeepCtx.Err() != nil {
			http.Error(w, "Core stopping", http.StatusServiceUnavailable)
			return
		}
		handler.ServeHTTP(w, r)
	}), BaseContext: func(net.Listener) context.Context { return upkeepCtx }, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10}
	listener, err := net.Listen("tcp", server.Addr)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("skiff listening %s", server.Addr)
	go a.refreshProjectMemories(upkeepCtx)
	go a.runWorkerReceiptReconciliation(upkeepCtx)
	go a.runForegroundRecovery(upkeepCtx)
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-upkeepCtx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}()
	if err = server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	stopUpkeep()
	stopMemorySaves()
	<-upkeepDone
	<-shutdownDone
}
