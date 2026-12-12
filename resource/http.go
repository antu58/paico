package resource

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/lib/pq"
)

type input map[string]json.RawMessage

func (i input) str(k string) string {
	var x string
	_ = json.Unmarshal(i[k], &x)
	return strings.TrimSpace(x)
}
func (i input) def(k, d string) string {
	if x := i.str(k); x != "" {
		return x
	}
	return d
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
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func recoverHTTP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				switch e := v.(type) {
				case apiError:
					body := map[string]string{"error": e.message}
					if code, _, ok := strings.Cut(e.message, ":"); ok && regexp.MustCompile("^[A-Z][A-Z0-9_]+$").MatchString(code) {
						body["code"] = code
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

func boolField(i input, k string, fallback bool) bool {
	if raw, ok := i[k]; ok {
		var b bool
		require(string(raw) != "null" && json.Unmarshal(raw, &b) == nil, 400, "invalid "+k)
		return b
	}
	return fallback
}
func intField(i input, k string, fallback int) int {
	if _, ok := i[k]; ok {
		v := i.integer(k)
		require(v >= -2147483648 && v <= 2147483647, 400, "invalid "+k)
		return int(v)
	}
	return fallback
}

func (i input) integer(key string) int64 {
	var number int64
	require(string(i[key]) != "null" && json.Unmarshal(i[key], &number) == nil, 400, "invalid "+key)
	return number
}

func validateThinking(v string) {
	require(v == "" || strings.Contains("|off|minimal|low|medium|high|xhigh|max|", "|"+v+"|") && !strings.Contains(v, "|"), 400, "invalid thinking level")
}
func metadataList(i input, key string) []string {
	var values []string
	require(json.Unmarshal(i[key], &values) == nil, 400, "invalid "+key)
	require(len(values) <= 32, 400, "too many "+key)
	out := []string{}
	for _, v := range values {
		v = strings.ToLower(strings.TrimSpace(v))
		require(v != "" && len(v) <= 128, 400, "invalid "+key)
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}
func tx(ctx context.Context, db *sql.DB, fn func(*sql.Tx)) {
	t, err := db.BeginTx(ctx, nil)
	must(err)
	defer t.Rollback()
	fn(t)
	must(t.Commit())
}

var platformSlug = regexp.MustCompile("^[a-z0-9][a-z0-9_-]{0,95}$")
