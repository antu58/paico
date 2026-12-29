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
	"net/url"
	"os"
	"os/signal"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/antu58/paico/server/eventbus"
	"github.com/antu58/paico/server/internal/connector"
	"github.com/antu58/paico/server/internal/region"
	"github.com/lib/pq"
)

//go:embed migrations/*.sql
var migrations embed.FS

type app struct {
	seats                       *seatPolicy
	deviceUsage                 func(context.Context, deviceUsage)
	extensions                  map[string]hostExtensions
	sourceSecret                string
	db                          *sql.DB
	platformSkillMu             sync.Mutex
	root, issuer, gatewayIP     string
	nodesMu, callsMu            sync.Mutex
	fileLocks                   accountLocks
	preferences                 preferenceQueue
	nodes                       map[string]*nodeConn
	calls                       map[string]callContext
	contextPlans                sync.Map // session ID -> prepared context checkpoint (references only)
	approvals                   sync.Map // activity ID -> approvalWaiter
	imOnce                      sync.Once
	imQueue                     *imDispatcher
	managerOnce                 sync.Once
	connectorManager            *connector.Manager
	mcpTransport                *http.Transport
	connectorHTTP               connectorHTTPOptions
	registerMu                  sync.Mutex
	deviceTickets               map[string]deviceTicket
	avatars                     *avatarStore
	attachmentIdentity          attachmentIdentity
	userAvatarIdentity          attachmentIdentity
	userAvatarDirectoryIdentity attachmentIdentity
	userAvatarCache             userAvatarLRU
	transferMu                  sync.Mutex
	transferEntries             map[string]transferEntry
	presenceMu                  sync.Mutex
	browserEntries              map[string]browserPresence
	liveBus                     eventbus.Bus
	chatStreams                 chatStreamRegistry
	foregroundOnce              sync.Once
	foregroundQueue             *foregroundDispatcher
	collaborationOnce           sync.Once
	collaborationQueue          *collaborationDispatcher
	scheduleOnce                sync.Once
	scheduleQueue               *scheduleDispatcher
	webhookOnce                 sync.Once
	webhookQueue                *webhookDispatcher
}
type contextKey struct{}
type actor struct {
	Subject, UserID string
	Expires         time.Time
}
type callContext struct {
	host                           *hostTurn
	IngressID, TrustMode           string
	historyAudience                string // Trusted projection chosen before this turn's first call.
	Tools                          *toolFacts
	mcpResults                     *sync.Map // private to this issued turn, never shared across retries
	Actor                          actor
	Bot, Permission                string
	Session, Turn, SourceMessageID string
	TaskID                         string
	SourceTaskID                   string // Immutable task attached to a trusted continuation.
	Until                          time.Time
	Scheduled                      bool
	Collaboration                  bool
	IM                             bool
	External                       bool
	RootOrigin, WorkspaceWriteMode string
	ChatEngine                     string
	DeviceReceipt                  bool
	sourceGuard                    *sourceGuard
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
func strictQuery(r *http.Request, allowed ...string) url.Values {
	q, err := url.ParseQuery(r.URL.RawQuery)
	require(err == nil, 400, "invalid query string")
	for k, values := range q {
		require(len(values) == 1 && slices.Contains(allowed, k), 400, "unsupported or duplicate query parameter")
	}
	return q
}

func readInput(w http.ResponseWriter, r *http.Request) input {
	return readInputLimit(w, r, 2<<20)
}
func readInputLimit(w http.ResponseWriter, r *http.Request, limit int64) input {
	var i input
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	if err := d.Decode(&i); err != nil || i == nil {
		argument(false, 400, argInvalidObject, "invalid JSON object")
	}
	if d.Decode(new(any)) != io.EOF {
		fail(400, "unexpected trailing JSON")
	}
	return i
}

type apiError struct {
	status         int
	message        string
	reason         argumentReason
	forbiddenField string // Validated contract name only.
}

type argumentReason string

const (
	argInvalidObject      argumentReason = "invalid_object"
	argMissingField       argumentReason = "missing_field"
	argUnknownField       argumentReason = "unknown_field"
	argInvalidField       argumentReason = "invalid_field"
	argInvalidLength      argumentReason = "invalid_length"
	argInvalidEnum        argumentReason = "invalid_enum"
	argInvalidCombination argumentReason = "invalid_combination"
	argForbiddenField     argumentReason = "forbidden_field"
	argInvalidReference   argumentReason = "invalid_reference"
)

// Only fixed hints and validated contract keys (with generated indexes) may reach Host.
func argument(ok bool, status int, reason argumentReason, hint string) {
	if !ok {
		panic(apiError{status: status, reason: reason, message: hint})
	}
}

func fail(s int, m string) { panic(apiError{status: s, message: m}) }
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
	if w.Header().Get("Cache-Control") == "" {
		w.Header().Set("Cache-Control", "no-store")
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func recoverHTTP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Language", region.Negotiate(r.Header.Values("Accept-Language"), ""))
		defer func() {
			if v := recover(); v != nil {
				// ReverseProxy already sent the headers. Let net/http abort
				// the partial stream without appending a second response.
				if v == http.ErrAbortHandler {
					panic(v)
				}
				switch e := v.(type) {
				case devicePaused:
					message := e.message(w.Header().Get("Content-Language"))
					jsonOut(w, 403, map[string]any{"code": devicePausedCode, "error": message, "message": message})
				case hostError:
					e.write(w)
				case executionRouteError:
					jsonOut(w, 409, map[string]any{"error": e.route.Message, "code": strings.ToUpper(e.route.Status), "execution_route": e.route, "failure": e.failure})
				case versionConflict:
					jsonOut(w, 409, map[string]any{"code": "VERSION_CONFLICT", "error": "stale " + e.field, e.field: e.current, "current_" + e.field: e.current})
				case apiError:
					body := map[string]string{"error": e.message}
					if code, _, ok := strings.Cut(e.message, ":"); ok && strings.ToUpper(code) == code && !strings.Contains(code, " ") {
						switch code {
						case "DEVICE_SECRET_EXISTS":
							body["code"] = "secret_exists"
							body["error"] = "该密钥名已存在"
						case "DEVICE_SECRET_OFFLINE":
							body["code"] = "node_offline"
							body["error"] = "设备离线，暂时无法查看或修改本机密钥"
						default:
							body["code"] = code
						}
					}
					jsonOut(w, e.status, body)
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
	argument(s != "" && len(s) <= 512, 400, argInvalidField, "required field missing or too long")
	return s
}
func env(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

type querier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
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
	if len(files) != 1 || files[0].Name() != "001_initial.sql" {
		return errors.New("expected only 001_initial.sql")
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
func (a *app) account(ctx context.Context, sub string, firstRequest ...http.Header) (string, string) {
	var preferred, user string
	tx(ctx, a.db, func(t *sql.Tx) {
		exec(ctx, t, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", sub)
		var active bool
		err := t.QueryRowContext(ctx, `SELECT u.id,u.deleted_at IS NULL,coalesce(u.preferred_locale,'') FROM users u WHERE u.subject=$1`, sub).Scan(&user, &active, &preferred)
		if err == sql.ErrNoRows {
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
		a.initBuiltin(context.WithValue(ctx, languageKey{}, region.Negotiate(headers.Values("Accept-Language"), "")), t, user)
	})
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
		service := "skiff"
		if strings.HasPrefix(r.URL.Path, "/push/") {
			service = "skiff-push-devices"
		}
		if op == "setDeviceWork" {
			sid := h("X-Identity-Session-ID")
			require(h("X-Gateway-Principal-Type") == "user" && h("X-Gateway-Client-ID") == "skiff-client" &&
				h("X-Identity-Credential-Type") == "interactive" && sid != "" && len(sid) <= 256 && !strings.ContainsAny(sid, ", \t*"), 403, "interactive owner session required")
		}
		require(host == a.gatewayIP && h("X-Gateway-Service") == service && h("X-Gateway-Operation-ID") == op && h("X-Gateway-Authenticated") == "true" && h("X-Gateway-Context-Version") == "1" && h("X-Gateway-Principal-Type") == "user", 401, "trusted gateway user required")
		subject := h("X-User-Subject")
		expires, err := time.Parse(time.RFC3339Nano, h("X-User-Token-Expires-At"))
		require(subject != "" && h("X-Gateway-Issuer") == a.issuer && err == nil && expires.After(time.Now()), 401, "invalid or expired user")
		user, preferred := a.account(r.Context(), subject, r.Header)
		lang := region.Negotiate(r.Header.Values("Accept-Language"), preferred)
		w.Header().Set("Content-Language", lang)
		ctx := context.WithValue(r.Context(), languageKey{}, lang)
		r = r.WithContext(context.WithValue(ctx, contextKey{}, actor{subject, user, expires}))
		if a.seats != nil {
			var ok bool
			r, ok = a.admitSeat(w, r, op)
			if !ok {
				return
			}
		}
		if node := r.PathValue("nodeId"); node != "" {
			switch op {
			case "getNode", "updateNode", "deleteNode", "renewNodeConnection", "setDeviceWork":
			default:
				requireDeviceWork(ctx, a.db, user, node)
			}
		}
		handler(w, r)
	}
}
func who(r *http.Request) actor { return r.Context().Value(contextKey{}).(actor) }
func (a *app) owner(ctx context.Context, q querier, p actor) bool {
	return exists(ctx, q, "SELECT 1 FROM users WHERE id=$1 AND subject=$2 AND deleted_at IS NULL", p.UserID, p.Subject)
}
func (a *app) requireOwner(r *http.Request) {
	require(a.owner(r.Context(), a.db, who(r)), 403, "user access denied")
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
	add("GET", "/api/v1/nodes/{nodeId}/secrets", "listNodeSecrets", a.secretsHTTP)
	add("PUT", "/api/v1/nodes/{nodeId}/secrets/{name}", "putNodeSecret", a.secretsHTTP)
	add("DELETE", "/api/v1/nodes/{nodeId}/secrets/{name}", "deleteNodeSecret", a.secretsHTTP)
	add("GET", "/api/v1/search", "searchWorkspace", a.searchWorkspace)

	add("GET", "/api/v1/collaborations", "listCollaborations", a.listCollaborations)
	add("POST", "/api/v1/collaborations/{id}/cancel", "cancelCollaboration", a.cancelCollaborationHTTP)
	add("GET", "/api/v1/bots/{id}/topics", "listTopics", a.topics)
	add("POST", "/api/v1/bots/{id}/topics", "createTopic", a.topics)
	add("GET", "/api/v1/sessions/{id}/cache", "getSessionCache", a.sessionCache)
	add("DELETE", "/api/v1/sessions/{id}/cache", "clearSessionCache", a.sessionCache)
	add("PATCH", "/api/v1/sessions/{id}/topic", "updateTopic", a.updateTopic)
	add("POST", "/api/v1/sessions/{id}/topic-split", "decideTopicSplit", a.decideTopicSplit)
	add("GET", "/api/v1/bots/{id}/sessions", "listChatSessions", a.chatSessions)
	add("POST", "/api/v1/bots/{id}/sessions", "createChatSession", a.chatSessions)
	const resource = "/api/v1/message-resources/{id}"
	add("GET", resource, "getMessageResource", a.messageResource)
	add("GET", resource+"/files/{file}", "readMessageFile", a.messageResource)
	add("GET", resource+"/versions/{version}", "readArtifactVersion", a.messageResource)
	add("GET", resource+"/versions/{version}/canvas", "readCanvas", a.canvas)
	add("PUT", resource+"/versions/{version}/canvas", "saveCanvas", a.canvas)
	add("POST", resource+"/{action}", "controlMessageTransfer", a.messageResource)
	add("GET", "/api/v1/sessions/{id}/messages", "listChatSessionMessages", a.chatSessionMessages)
	add("POST", "/api/v1/sessions/{id}/retry", "retryChatSession", a.retryChatSession)
	add("POST", "/api/v1/sessions/{id}/stop", "stopChatSession", a.stopChatSession)
	add("DELETE", "/api/v1/sessions/{id}/queue/{messageId}", "cancelQueuedMessage", a.cancelQueuedMessage)
	add("POST", "/api/v1/sessions/{id}/queue/{messageId}/interrupt", "interruptWithQueuedMessage", a.interruptWithQueuedMessage)
	add("POST", "/api/v1/sessions/{id}/close", "closeChatSession", a.closeChatSession)
	add("POST", "/api/v1/sessions/{id}/read", "readChatSession", a.readChatSession)
	add("DELETE", "/api/v1/sessions/{id}", "deleteChatSession", a.deleteChatSession)
	add("PATCH", "/api/v1/sessions/{id}/state", "updateChatSession", a.updateChatSession)
	add("POST", "/api/v1/sessions/{id}/title/generate", "generateChatSessionTitle", a.generateChatSessionTitle)
	add("POST", "/api/v1/bots/{id}/chat", "plainChat", a.plainChat)
	add("GET", "/api/me", "me", a.me)
	add("GET", "/api/v1/seats", "readSeat", a.seatHTTP)
	add("GET", "/api/v1/seats/stream", "streamSeat", a.seatStream)
	add("POST", "/api/v1/seats/swap", "swapSeat", a.seatHTTP)
	add("POST", "/api/v1/seats/cancel", "cancelSeat", a.seatHTTP)
	add("POST", "/api/v1/seats/logout", "logoutSeat", a.seatHTTP)
	base := "/api/v1"

	add("GET", base+"/me/profile", "getUserProfile", a.getUserProfile)
	add("PATCH", base+"/me/profile", "updateUserProfile", a.updateUserProfile)
	add("PUT", base+"/me/avatar", "putUserAvatar", a.putUserAvatar)
	add("DELETE", base+"/me/avatar", "deleteUserAvatar", a.deleteUserAvatar)
	add("GET", base+"/users/{userId}/avatar/{sha256}", "readUserAvatar", a.userAvatarContent)
	add("HEAD", base+"/users/{userId}/avatar/{sha256}", "headUserAvatar", a.userAvatarContent)
	add("GET", base+"/mcp-servers", "listMCPServers", a.mcpServersHTTP)
	add("POST", base+"/mcp-servers", "createMCPServer", a.mcpServersHTTP)
	add("PATCH", base+"/mcp-servers/{id}", "updateMCPServer", a.mcpServersHTTP)
	add("POST", base+"/mcp-servers/{id}/refresh", "refreshMCPServer", a.mcpServersHTTP)
	add("DELETE", base+"/mcp-servers/{id}", "deleteMCPServer", a.mcpServersHTTP)

	add("GET", base+"/workspace", "workspaceSnapshot", a.workspaceSnapshot)
	add("PATCH", base+"/workspace/onboarding", "dismissOnboarding", a.dismissOnboarding)
	add("GET", base+"/workspace/delta", "workspaceDelta", a.workspaceDelta)
	add("GET", base+"/workspace/streams", "workspaceStreams", a.workspaceStreams)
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
	for _, t := range []string{"bots", "skills"} {
		path := base + "/" + t
		add("GET", path, "list_"+t, func(w http.ResponseWriter, r *http.Request) { a.list(w, r, t) })
		add("GET", path+"/{id}", "get_"+t, func(w http.ResponseWriter, r *http.Request) { a.get(w, r, t) })
		add("POST", path, "create_"+t, func(w http.ResponseWriter, r *http.Request) { a.create(w, r, t) })
		add("PATCH", path+"/{id}", "update_"+t, func(w http.ResponseWriter, r *http.Request) { a.update(w, r, t) })
		add("DELETE", path+"/{id}", "delete_"+t, func(w http.ResponseWriter, r *http.Request) { a.remove(w, r, t) })
	}
	add("POST", base+"/tasks", "createTask", a.createOwnerTask)
	add("POST", base+"/sessions/{id}/pai-create", "decidePai", a.decidePai)
	add("POST", base+"/sessions/{id}/pai-delete", "decidePaiDelete", a.decidePaiDelete)
	add("POST", base+"/sessions/{id}/approvals/{approval}", "answerApproval", a.answerApproval)
	add("GET", base+"/tasks", "listTasks", a.listTasks)
	add("POST", base+"/tasks/{id}/start", "startTask", func(w http.ResponseWriter, r *http.Request) { a.taskHTTP(w, r, "start") })
	add("PATCH", base+"/tasks/{id}", "updateTask", func(w http.ResponseWriter, r *http.Request) { a.taskHTTP(w, r, "") })
	add("POST", base+"/tasks/{id}/reopen", "reopenTask", func(w http.ResponseWriter, r *http.Request) { a.taskHTTP(w, r, "reopen") })
	add("GET", base+"/bots/{id}/collaborators", "lookupBots", a.collaborators)
	add("GET", base+"/bots/{id}/execution-route", "resolveExecutionRoute", a.executionRouteHTTP)
	add("POST", base+"/sessions/{id}/execution", "confirmExecution", a.confirmExecution)
	add("POST", base+"/sessions/{id}/worker-decision", "answerWorkerDecision", a.answerWorkerDecision)
	add("POST", base+"/sessions/{id}/workspace-action", "answerWorkspaceAction", a.answerWorkspaceActionHTTP)
	add("GET", base+"/bot-avatars", "listBotAvatars", a.avatarPool)
	add("POST", base+"/bot-avatar-files/{id}/download", "downloadBotAvatar", a.avatarDownload)
	add("GET", base+"/bot-avatar-content/{id}", "readBotAvatar", a.avatarContent)
	add("GET", base+"/nodes/{nodeId}/agents", "listNodeAgents", a.nodeAgents)
	add("POST", base+"/nodes/{nodeId}/agents", "createNodeAgent", a.nodeAgents)
	add("GET", base+"/nodes/{nodeId}/tools", "listDeviceTools", a.deviceToolsAPI)
	add("POST", base+"/nodes/{nodeId}/tools/{tool}/{operation}", "manageDeviceTool", a.deviceToolsAPI)
	add("POST", base+"/nodes/{nodeId}/tools/{tool}/login/start", "startDeviceToolLogin", a.deviceToolsAPI)
	add("GET", base+"/nodes/{nodeId}/tools/login/{session_id}", "getDeviceToolLogin", a.deviceToolsAPI)
	add("POST", base+"/nodes/{nodeId}/tools/login/{session_id}/cancel", "cancelDeviceToolLogin", a.deviceToolsAPI)
	add("DELETE", base+"/nodes/{nodeId}/tools/{tool}", "logoutDeviceTool", a.deviceToolsAPI)
	add("PUT", base+"/nodes/{nodeId}/models", "registerNodeModel", a.registerNodeModel)
	add("POST", base+"/nodes/{nodeId}/probe-agents", "probeNodeAgents", a.probeNodeAgents)
	add("POST", base+"/nodes/{nodeId}/cli/{tool}", "manageNodeCLI", a.manageNodeCLI)
	add("GET", base+"/nodes/{nodeId}/cli/{tool}", "getNodeCLI", a.manageNodeCLI)
	add("PATCH", base+"/nodes/{nodeId}/agents/{agentId}", "updateNodeAgent", a.nodeAgents)
	add("DELETE", base+"/nodes/{nodeId}/agents/{agentId}", "deleteNodeAgent", a.nodeAgents)
	add("GET", base+"/nodes/{nodeId}/agents/{agentId}/reset-credits", "readCodexResetCredits", a.codexResetCredits)
	add("POST", base+"/nodes/{nodeId}/agents/{agentId}/reset-credits/consume", "consumeCodexResetCredit", a.codexResetCredits)
	add("DELETE", base+"/nodes/{nodeId}", "deleteNode", a.deleteNode)
	add("PUT", base+"/nodes/{nodeId}/accepting-work", "setDeviceWork", a.setDeviceWork)
	add("PATCH", base+"/nodes/{nodeId}", "updateNode", a.updateNode)
	add("POST", base+"/nodes/{nodeId}/update", "triggerNodeUpdate", a.triggerNodeUpdate)

	add("GET", base+"/bots/{id}/skills", "listBotSkills", a.botSkills)
	add("GET", base+"/skills/{id}/versions", "listSkillVersions", a.skillVersions)
	add("GET", base+"/skills/{id}/versions/{version}", "getSkillVersion", a.skillVersions)
	add("GET", base+"/skills/{id}/references", "readSkillReference", a.readSkillReference)
	add("POST", base+"/bots/{id}/skills", "mountSkill", a.botSkills)
	add("DELETE", base+"/bots/{id}/skills/{skill}", "unmountSkill", a.botSkills)
	add("POST", base+"/bots/{id}/workers", "dispatchWorker", a.dispatchHTTP)
	add("GET", base+"/workers", "listWorkers", a.workers)
	add("GET", base+"/workers/{id}", "getWorker", a.workers)
	add("POST", base+"/workers/{id}/cancel", "cancelWorker", a.cancelWorker)
	add("GET", base+"/workers/{id}/skills/{skill}/{version}", "downloadSkill", a.downloadSkill)
	add("POST", base+"/bots/{id}/retry-setup", "retryBotSetup", a.retrySetup)
	add("POST", base+"/bots/first", "createFirstPai", a.firstPai)
	add("GET", base+"/nodes/{nodeId}", "getNode", a.agents)
	add("GET", base+"/nodes", "listAgents", a.agents)
	add("GET", base+"/bots/{id}/connectors", "listBotConnectors", a.listBotConnectors)
	add("POST", base+"/bots/{id}/connectors", "createBotConnector", func(w http.ResponseWriter, r *http.Request) { a.saveConnector(w, r, true) })
	add("PATCH", base+"/bots/{id}/connectors/{connectorId}", "updateBotConnector", func(w http.ResponseWriter, r *http.Request) { a.saveConnector(w, r, false) })
	add("DELETE", base+"/bots/{id}/connectors/{connectorId}", "deleteBotConnector", a.deleteBotConnector)
	add("GET", base+"/bots/{id}/connectors/{connectorId}/status", "botConnectorStatus", a.connectorStatus)
	add("POST", base+"/bots/{id}/connectors/{connectorId}/test", "testBotConnector", a.testConnector)
	add("POST", base+"/bots/{id}/connectors/{connectorId}/rotate-secret", "rotateBotConnectorSecret", a.rotateWebhookConnector)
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
	if len(os.Getenv("FILE_AUTH_TOKEN")) >= 32 {
		// File Platform calls Core directly; never publish this in either gateway contract.
		m.HandleFunc("/internal/v1/authorization/check", a.fileAuthorization)
	}
	m.HandleFunc("GET /internal/v1/managed-host", a.managedHost)
	m.HandleFunc("POST /internal/v1/managed-host", a.managedHost)
	for _, rt := range a.routes() {
		handler := a.auth(rt.Op, rt.Handler)
		if rt.Op == "readBotAvatar" || rt.Op == "receiveBotWebhook" {
			handler = rt.Handler
		}
		if rt.Op == "terminalSocket" || rt.Op == "desktopSocket" {
			handler = a.sessionAuth(rt.Op, strings.TrimSuffix(rt.Op, "Socket"), rt.Handler)
		}
		m.HandleFunc(rt.Method+" "+rt.Path, handler)
	}
	for _, rt := range a.adminRoutes() {
		m.HandleFunc(rt.Method+" "+rt.Path, a.adminAuth(rt.Method != "GET", rt.Handler))
	}
	if a.seats != nil {
		m.HandleFunc("GET /notifications/stream", a.auth("streamWorkspaceEvents", a.seatProxy))
		m.HandleFunc("POST /push/v1/devices/register", a.auth("registerPushDevice", a.seatProxy))
		m.HandleFunc("POST /push/v1/devices/{deviceId}/heartbeat", a.auth("heartbeatPushDevice", a.seatProxy))
		m.HandleFunc("DELETE /push/v1/devices/{deviceId}", a.auth("unregisterPushDevice", a.seatProxy))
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
		if rt.Op == "readBotAvatar" || rt.Op == "receiveBotWebhook" {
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
	// The gateway verifies the resource token audience, scope and issuer for each operation.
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
func recoverWorkerStateContext(ctx context.Context, db *sql.DB) error {
	t, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer t.Rollback()
	if _, err = t.ExecContext(ctx, "UPDATE agent_nodes SET online=false WHERE online; UPDATE node_agents SET ready=false; UPDATE bots SET setup_status='failed',setup_error='Setup interrupted by server restart' WHERE setup_status='initializing';"); err != nil {
		return err
	}
	cancelLivePermissions(ctx, t, "", "")
	zh := workerFailureJSON("execution_interrupted", "服务重启，任务中断", region.Chinese)
	en := workerFailureJSON("execution_interrupted", "Task interrupted by a service restart.", region.English)
	rows, err := t.QueryContext(ctx, `UPDATE workers w SET status='failed',updated_at=now(),
 failure=CASE WHEN `+recoveryChinese+` THEN $2::jsonb ELSE $3::jsonb END,
 log_summary=CASE WHEN `+recoveryChinese+` THEN $2::jsonb->>'reason' ELSE $3::jsonb->>'reason' END
 FROM users u
 WHERE w.user_id=u.id AND w.status IN ('queued','running') AND NOT EXISTS(SELECT 1 FROM worker_commands c WHERE (c.user_id,c.node_id,c.worker_id)=(w.user_id,w.node_id,w.id) AND c.command_type='worker_resume' AND c.started_at IS NULL) RETURNING w.user_id,w.id`, region.DefaultLocale(), zh, en)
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
	interruptMessageTransfers(ctx, t)
	for _, row := range failed {
		syncWorker(ctx, t, row[0], row[1])
	}
	return t.Commit()
}

func startServer(usage func(context.Context, deviceUsage)) {
	if err := region.Validate(); err != nil {
		log.Fatal(err)
	}
	a := &app{deviceUsage: usage, root: env("WORKSPACE_ROOT", "/data/workspaces"), issuer: os.Getenv("IDENTITY_ISSUER"), gatewayIP: os.Getenv("GATEWAY_IP"), sourceSecret: os.Getenv("PAICO_SOURCE_SECRET"), extensions: configuredExtensions(), nodes: map[string]*nodeConn{}, calls: map[string]callContext{}, avatars: newAvatarStore()}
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
	if a.issuer == "" || net.ParseIP(a.gatewayIP) == nil || len(strings.TrimSpace(a.sourceSecret)) < 32 {
		log.Fatal("missing trusted gateway or source key configuration")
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
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	wait, err := time.ParseDuration(env("CORE_LOCK_WAIT", "30s"))
	if err != nil || wait <= 0 {
		log.Fatal("invalid CORE_LOCK_WAIT")
	}
	lockCtx, cancel := context.WithTimeout(ctx, wait)
	leader, err := acquireCoreLock(lockCtx, db)
	cancel()
	if err != nil {
		log.Fatalf("cannot acquire Core leadership: %v", err)
	}
	defer releaseCoreLock(leader)
	a.configureSeats(ctx)
	go monitorCoreLock(ctx, leader, stop)
	a.initRecommendedSkills(ctx)
	a.refreshBuiltinSkills(ctx)

	a.recoverAsyncDeletions(ctx)
	// In-flight HTTP turns cannot resume after a server restart. Confirmed
	// Workers are reconciled in the same recovery transaction.
	a.recoverChatTurns(ctx)
	tx(ctx, db, func(t *sql.Tx) { expireApprovals(ctx, t, "", "") })
	if err = recoverWorkerStateContext(ctx, db); err != nil {
		log.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, "UPDATE device_session_audit SET closed_at=now() WHERE closed_at IS NULL"); err != nil {
		log.Fatal(err)
	}
	a.recoverDeletedSkills(ctx)
	a.recoverWebhooks(ctx)
	if addr := os.Getenv("REDIS_ADDR"); addr != "" {
		bus := &eventbus.Redis{Addr: addr, Password: os.Getenv("REDIS_PASSWORD")}
		defer bus.Close()
		a.liveBus = bus
		go eventbus.RunOutbox(ctx, db, a.liveBus)
		go a.runBrowserPresence(ctx)
	} else {
		log.Print("REDIS_ADDR not configured; committed workspace events remain in outbox")
	}
	a.recoverIMTurns(ctx)
	a.recoverCollaborationTurns(ctx)
	go a.webhookDispatcher().run(ctx)
	go a.scheduler().run(ctx)

	go a.imManager().Run(ctx)
	go a.imDispatcher().run(ctx)
	go a.runConnectorWebhooks(ctx)
	go a.runAvatarSeed()
	go a.runUserAvatarCleanup(ctx)
	go a.runDeletedUserAvatarReconciliation(ctx)
	go a.collaborationDispatcher().run(ctx)
	go a.foregroundDispatcher().run(ctx)
	if os.Getenv("EVENT_NATS_URL") != "" {
		stopEvents, err := a.startEventPlatform(ctx)
		if err != nil {
			log.Fatal(err)
		}
		defer stopEvents()
	} else {
		go a.runDomainEvents(ctx)
	}
	go a.expireMobileNodes()
	go a.runWorkspaceChangePruning(ctx)
	go a.expireTransfers()

	if err := checkCoreLock(ctx, leader); err != nil {
		log.Fatal(err)
	}
	handler := a.handler()
	server := &http.Server{Addr: env("LISTEN_ADDR", ":8080"), Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ctx.Err() != nil {
			http.Error(w, "Core stopping", http.StatusServiceUnavailable)
			return
		}
		handler.ServeHTTP(w, r)
	}), BaseContext: func(net.Listener) context.Context { return ctx }, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10}
	listener, err := net.Listen("tcp", server.Addr)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("skiff listening %s", server.Addr)
	go a.runForegroundRecovery(ctx)
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}()
	if err = server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	stop()
	<-shutdownDone
}
