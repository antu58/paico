package files

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// safeInlineMIMETypes strictly enumerates MIME types safe to render inline on
// the data plane (always paired with X-Content-Type-Options: nosniff and
// Content-Security-Policy: sandbox). Active content such as HTML, SVG, XHTML,
// XML, and JavaScript MUST NEVER be added here and is forced to attachment.
var safeInlineMIMETypes = map[string]bool{
	"image/png":       true,
	"image/jpeg":      true,
	"image/webp":      true,
	"image/gif":       true,
	"video/mp4":       true,
	"video/webm":      true,
	"application/pdf": true,
	"text/plain":      true,
}

type HTTPServer struct {
	Service        *Service
	Auth           *Authenticator
	AllowedOrigins map[string]bool

	// Storage aliases apply only after the current issuer and operation are verified.
	WorkloadOwnerIssuer   string
	WorkloadOwnerSubjects []string
}

type controlHandler func(http.ResponseWriter, *http.Request, Principal) error

// SplitControlHandlers isolates the two credential types on independently
// firewalled listeners. Both still use the full operation-specific authenticator.
func (s *HTTPServer) SplitControlHandlers() (workload, gateway http.Handler) {
	control := s.ControlHandler()
	workload = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for name := range r.Header {
			header := strings.ToLower(name)
			if strings.HasPrefix(header, "x-gateway-") || strings.HasPrefix(header, "x-user-") || strings.HasPrefix(header, "x-workload-") {
				writeError(w, r, &Fault{Status: http.StatusUnauthorized, Code: "wrong_control_listener", Message: "identity context is not accepted on the workload listener"})
				return
			}
		}
		if len(r.Header.Values("Authorization")) == 0 && !healthRequest(r) {
			writeError(w, r, &Fault{Status: http.StatusUnauthorized, Code: "service_credential_required", Message: "a workload credential is required"})
			return
		}
		control.ServeHTTP(w, r)
	})
	gateway = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.Header.Values("Authorization")) != 0 {
			writeError(w, r, &Fault{Status: http.StatusUnauthorized, Code: "wrong_control_listener", Message: "workload credentials are not accepted on the Gateway listener"})
			return
		}
		control.ServeHTTP(w, r)
	})
	return workload, gateway
}

func healthRequest(r *http.Request) bool {
	return (r.Method == http.MethodGet || r.Method == http.MethodHead) && (r.URL.Path == "/health/live" || r.URL.Path == "/health/ready")
}

func (s *HTTPServer) ControlHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health/live", s.healthLive("fileManagementHealthLive"))
	mux.HandleFunc("GET /health/ready", s.healthReady("fileManagementHealthReady"))
	mux.Handle("POST /v1/batches", s.control("fileManagementCreateBatch", s.createBatch))
	mux.Handle("POST /v1/my-batches", s.control("fileManagementCreatePersonalBatch", s.createPersonalBatch))
	mux.Handle("POST /v1/my-batches/{batchId}/complete", s.control("fileManagementCompletePersonalBatch", s.completePersonalBatch))
	mux.Handle("GET /v1/batches", s.control("fileManagementListBatches", s.listBatches))
	mux.Handle("GET /v1/batches/{batchId}", s.control("fileManagementGetBatch", s.getBatch))
	mux.Handle("POST /v1/batches/{batchId}/complete", s.control("fileManagementCompleteBatch", s.completeBatch))
	mux.Handle("DELETE /v1/batches/{batchId}", s.control("fileManagementDeleteBatch", s.deleteBatch))
	mux.Handle("GET /v1/uploads/{uploadId}", s.control("fileManagementGetUpload", s.getUpload))
	mux.Handle("POST /v1/uploads/{uploadId}/credentials", s.control("fileManagementRenewUploadCredential", s.renewUpload))
	mux.Handle("GET /v1/files", s.control("fileManagementListFiles", s.listFiles))
	mux.Handle("GET /v1/files/{fileId}", s.control("fileManagementGetFile", s.getFile))
	mux.Handle("POST /v1/files/{fileId}/read-credentials", s.control("fileManagementCreateReadCredential", s.createReadCredential))
	mux.Handle("POST /v1/files/{fileId}/download-urls", s.control("fileManagementCreateDownloadURL", s.createDownloadURL))
	mux.Handle("POST /v1/files/{fileId}/retain", s.control("fileManagementBindRetention", s.bindRetention))
	mux.Handle("POST /v1/files/{fileId}/release", s.control("fileManagementReleaseRetention", s.releaseRetention))
	mux.Handle("PUT /v1/files/{fileId}/retentions/{retentionId}", s.control("fileManagementRetainFile", s.retainFile))
	mux.Handle("DELETE /v1/files/{fileId}/retentions/{retentionId}", s.control("fileManagementReleaseFile", s.releaseFile))
	mux.Handle("DELETE /v1/files/{fileId}", s.control("fileManagementDeleteFile", s.deleteFile))
	return s.recover(mux)
}

func (s *HTTPServer) DataHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health/live", s.healthLive("fileManagementDataHealthLive"))
	mux.HandleFunc("GET /health/ready", s.healthReady("fileManagementDataHealthReady"))
	mux.HandleFunc("PUT /v1/uploads/{uploadId}/chunks/{chunkIndex}", s.putChunk)
	mux.HandleFunc("POST /v1/uploads/{uploadId}/complete", s.finalizeUpload)
	mux.HandleFunc("GET /v1/files/{fileId}/content", s.readContent)
	mux.HandleFunc("HEAD /v1/files/{fileId}/content", s.readContent)
	mux.HandleFunc("GET /v1/files/{fileId}/downloads/{downloadCapability}/{filename}", s.readContent)
	mux.HandleFunc("HEAD /v1/files/{fileId}/downloads/{downloadCapability}/{filename}", s.readContent)
	return s.recover(s.cors(mux))
}

func (s *HTTPServer) control(operation string, handler controlHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Operation-ID", operation)
		principal, err := s.Auth.Authenticate(r, operation)
		if err == nil {
			err = handler(w, r, s.storagePrincipal(principal))
		}
		if err != nil {
			writeError(w, r, err)
		}
	})
}

func (s *HTTPServer) storagePrincipal(p Principal) Principal {
	if s.WorkloadOwnerIssuer != "" && p.Type == "SERVICE" && strings.HasPrefix(p.ID, "workload:") &&
		p.Issuer != "" && p.Issuer == s.Auth.config.IdentityIssuer && slices.Contains(s.WorkloadOwnerSubjects, p.ID) {
		p.Issuer = s.WorkloadOwnerIssuer
	}
	return p
}

func (s *HTTPServer) healthLive(operation string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Operation-ID", operation)
		writeJSON(w, http.StatusOK, map[string]string{"service": "file-service", "status": "ok"})
	}
}

func (s *HTTPServer) healthReady(operation string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Operation-ID", operation)
		if s.Service == nil {
			writeError(w, r, &Fault{Status: http.StatusServiceUnavailable, Code: "service_not_ready", Message: "file service is not initialized"})
			return
		}
		if err := s.Service.Ready(r.Context()); err != nil {
			log.Printf("WARN readiness check failed operation=%s: %v", operation, err)
			writeError(w, r, &Fault{Status: http.StatusServiceUnavailable, Code: "service_not_ready", Message: "storage or metadata backend is not ready"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"service": "file-service", "status": "ok"})
	}
}

func (s *HTTPServer) createBatch(w http.ResponseWriter, r *http.Request, actor Principal) error {
	var request CreateBatchRequest
	if err := readJSON(w, r, &request); err != nil {
		return err
	}
	result, created, err := s.Service.CreateBatch(actor, singleHeader(r, "Idempotency-Key"), request)
	if err != nil {
		return err
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, result)
	return nil
}

func (s *HTTPServer) createPersonalBatch(w http.ResponseWriter, r *http.Request, actor Principal) error {
	if actor.Type != "USER" {
		return &Fault{Status: http.StatusForbidden, Code: "user_required", Message: "个人上传需要用户身份"}
	}
	return s.createBatch(w, r, actor)
}

func (s *HTTPServer) completePersonalBatch(w http.ResponseWriter, r *http.Request, actor Principal) error {
	if actor.Type != "USER" {
		return &Fault{Status: http.StatusForbidden, Code: "user_required", Message: "个人上传需要用户身份"}
	}
	batch, err := s.Service.GetBatch(r.PathValue("batchId"))
	if err != nil {
		return err
	}
	if batch.Batch.Producer != actor {
		return &Fault{Status: http.StatusForbidden, Code: "producer_mismatch", Message: "仅上传人可完成个人批次"}
	}
	return s.completeBatch(w, r, actor)
}

func (s *HTTPServer) getBatch(w http.ResponseWriter, r *http.Request, _ Principal) error {
	result, err := s.Service.GetBatch(r.PathValue("batchId"))
	if err == nil {
		writeJSON(w, http.StatusOK, result)
	}
	return err
}

func (s *HTTPServer) completeBatch(w http.ResponseWriter, r *http.Request, actor Principal) error {
	batch, err := s.Service.GetBatch(r.PathValue("batchId"))
	if err != nil {
		return err
	}
	if batch.Batch.Producer != actor {
		return &Fault{Status: http.StatusForbidden, Code: "producer_mismatch", Message: "仅上传主体可完成批次"}
	}
	result, err := s.Service.CompleteBatch(r.PathValue("batchId"))
	if err == nil {
		writeJSON(w, http.StatusOK, result)
	}
	return err
}

func (s *HTTPServer) deleteBatch(w http.ResponseWriter, r *http.Request, actor Principal) error {
	if err := s.Service.DeleteBatch(actor, r.PathValue("batchId"), r.URL.Query().Get("reason")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *HTTPServer) getUpload(w http.ResponseWriter, r *http.Request, _ Principal) error {
	result, err := s.Service.GetUpload(r.PathValue("uploadId"))
	if err == nil {
		writeJSON(w, http.StatusOK, result)
	}
	return err
}

func (s *HTTPServer) renewUpload(w http.ResponseWriter, r *http.Request, actor Principal) error {
	result, err := s.Service.RenewUploadCredential(actor, r.PathValue("uploadId"))
	if err == nil {
		writeJSON(w, http.StatusCreated, result)
	}
	return err
}

func (s *HTTPServer) listFiles(w http.ResponseWriter, r *http.Request, _ Principal) error {
	filters, err := fileFiltersFromRequest(r)
	if err != nil {
		return err
	}
	result, err := s.Service.ListFiles(filters)
	if err == nil {
		writeJSON(w, http.StatusOK, result)
	}
	return err
}

func (s *HTTPServer) listBatches(w http.ResponseWriter, r *http.Request, _ Principal) error {
	filters, err := fileFiltersFromRequest(r)
	if err != nil {
		return err
	}
	if raw := r.URL.Query().Get("page"); raw != "" {
		filters.Page, err = strconv.Atoi(raw)
		if err != nil || filters.Page < 1 || filters.Page > 100000 {
			return invalid("invalid_query", "page must be within 1..100000")
		}
	}
	filters.Search = r.URL.Query().Get("q")
	result, err := s.Service.ListBatchFiles(filters)
	if err == nil {
		writeJSON(w, http.StatusOK, result)
	}
	return err
}

func fileFiltersFromRequest(r *http.Request) (FileFilters, error) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	createdFrom, err := queryTime(r, "createdFrom")
	if err != nil {
		return FileFilters{}, err
	}
	createdTo, err := queryTime(r, "createdTo")
	if err != nil {
		return FileFilters{}, err
	}
	if createdFrom != nil && createdTo != nil && createdFrom.After(*createdTo) {
		return FileFilters{}, invalid("invalid_time_range", "createdFrom must not be after createdTo")
	}
	return FileFilters{
		Namespace: r.URL.Query().Get("namespace"), Status: r.URL.Query().Get("status"),
		ProducerID: r.URL.Query().Get("producerId"), DeviceID: r.URL.Query().Get("deviceId"),
		BatchID: r.URL.Query().Get("batchId"), Cursor: r.URL.Query().Get("cursor"), Limit: limit,
		CreatedFrom: createdFrom, CreatedTo: createdTo,
	}, nil
}

func queryTime(r *http.Request, name string) (*time.Time, error) {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return nil, nil
	}
	value, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return nil, invalid("invalid_time", name+" must be an RFC3339 timestamp")
	}
	value = value.UTC()
	return &value, nil
}

func (s *HTTPServer) getFile(w http.ResponseWriter, r *http.Request, _ Principal) error {
	result, err := s.Service.GetFile(r.PathValue("fileId"))
	if err == nil {
		writeJSON(w, http.StatusOK, result)
	}
	return err
}

func (s *HTTPServer) createReadCredential(w http.ResponseWriter, r *http.Request, actor Principal) error {
	result, err := s.Service.CreateReadCredential(actor, r.PathValue("fileId"))
	if err == nil {
		writeJSON(w, http.StatusCreated, result)
	}
	return err
}

func (s *HTTPServer) createDownloadURL(w http.ResponseWriter, r *http.Request, actor Principal) error {
	result, err := s.Service.CreateDownloadURL(actor, r.PathValue("fileId"))
	if err == nil {
		writeJSON(w, http.StatusCreated, result)
	}
	return err
}

func (s *HTTPServer) bindRetention(w http.ResponseWriter, r *http.Request, actor Principal) error {
	var req RetainFileRequest
	if err := readOptionalJSON(w, r, &req); err != nil {
		return err
	}
	result, err := s.Service.RetainFileWithOptions(actor, r.PathValue("fileId"), req)
	if err == nil {
		writeJSON(w, http.StatusOK, result)
	}
	return err
}

func (s *HTTPServer) releaseRetention(w http.ResponseWriter, r *http.Request, actor Principal) error {
	var req ReleaseFileRequest
	if err := readOptionalJSON(w, r, &req); err != nil {
		return err
	}
	if err := s.Service.ReleaseFileWithOptions(actor, r.PathValue("fileId"), req); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *HTTPServer) retainFile(w http.ResponseWriter, r *http.Request, actor Principal) error {
	var req RetainFileRequest
	if err := readOptionalJSON(w, r, &req); err != nil {
		return err
	}
	req.RetentionID = r.PathValue("retentionId")
	result, err := s.Service.RetainFileWithOptions(actor, r.PathValue("fileId"), req)
	if err == nil {
		writeJSON(w, http.StatusOK, result)
	}
	return err
}

func (s *HTTPServer) releaseFile(w http.ResponseWriter, r *http.Request, actor Principal) error {
	if err := s.Service.ReleaseFile(actor, r.PathValue("fileId"), r.PathValue("retentionId")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *HTTPServer) deleteFile(w http.ResponseWriter, r *http.Request, actor Principal) error {
	condition := DeleteFileCondition{
		BatchID:   r.URL.Query().Get("expectedBatchId"),
		UploadID:  r.URL.Query().Get("expectedUploadId"),
		Namespace: r.URL.Query().Get("expectedNamespace"),
	}
	if err := s.Service.DeleteFileWithCondition(
		actor,
		r.PathValue("fileId"),
		r.URL.Query().Get("reason"),
		condition,
	); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *HTTPServer) putChunk(w http.ResponseWriter, r *http.Request) {
	index, err := strconv.Atoi(r.PathValue("chunkIndex"))
	if err != nil {
		writeError(w, r, invalid("invalid_chunk_index", "chunk index must be an integer"))
		return
	}
	receipt, created, err := s.Service.PutChunk(bearerToken(r), r.PathValue("uploadId"), index, singleHeader(r, "X-Chunk-SHA256"), r.Body)
	if err != nil {
		writeError(w, r, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, receipt)
}

func (s *HTTPServer) finalizeUpload(w http.ResponseWriter, r *http.Request) {
	upload, started, err := s.Service.FinalizeUpload(bearerToken(r), r.PathValue("uploadId"))
	if err != nil {
		writeError(w, r, err)
		return
	}
	status := http.StatusOK
	if started {
		status = http.StatusAccepted
	}
	writeJSON(w, status, upload)
}

func contentDispositionFor(mimeType, filename string, forceDownload bool) string {
	disposition := "attachment"
	if !forceDownload {
		mediaType, _, err := mime.ParseMediaType(mimeType)
		if err == nil && safeInlineMIMETypes[strings.ToLower(mediaType)] {
			disposition = "inline"
		}
	}
	formatted := mime.FormatMediaType(disposition, map[string]string{"filename": filename})
	if formatted == "" {
		return disposition
	}
	return formatted
}

func (s *HTTPServer) readContent(w http.ResponseWriter, r *http.Request) {
	bearer, signed := bearerToken(r), r.URL.Query().Get("capability")
	if pathCapability := r.PathValue("downloadCapability"); pathCapability != "" {
		if signed != "" {
			writeError(w, r, invalid("ambiguous_capability", "provide only one download capability"))
			return
		}
		signed = pathCapability
	}
	if bearer != "" && signed != "" {
		writeError(w, r, invalid("ambiguous_capability", "provide either an Authorization capability or a signed URL capability"))
		return
	}
	var content *os.File
	var metadata File
	var err error
	if signed != "" {
		content, metadata, err = s.Service.OpenContentFromURL(signed, r.PathValue("fileId"))
	} else {
		content, metadata, err = s.Service.OpenContent(bearer, r.PathValue("fileId"))
	}
	if err != nil {
		writeError(w, r, err)
		return
	}
	defer content.Close()
	if filename := r.PathValue("filename"); filename != "" && filename != metadata.OriginalName {
		writeError(w, r, notFound("file_not_found", "download filename does not match the file"))
		return
	}
	forceDownload := r.URL.Query().Get("download") == "1" || strings.EqualFold(r.URL.Query().Get("download"), "true")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox")
	w.Header().Set("Content-Type", metadata.MimeType)
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("ETag", `"sha256:`+metadata.SHA256+`"`)
	w.Header().Set("Content-Disposition", contentDispositionFor(metadata.MimeType, metadata.OriginalName, forceDownload))
	http.ServeContent(w, r, metadata.OriginalName, metadata.UpdatedAt, content)
}

func (s *HTTPServer) cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" && s.AllowedOrigins[origin] {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Chunk-SHA256")
			w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, PUT, POST, OPTIONS")
			w.Header().Set("Access-Control-Expose-Headers", "Accept-Ranges, Content-Length, Content-Range, Content-Disposition, ETag")
		}
		if r.Method == http.MethodOptions {
			if origin == "" || !s.AllowedOrigins[origin] {
				writeError(w, r, &Fault{Status: http.StatusForbidden, Code: "origin_forbidden", Message: "origin is not allowed"})
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *HTTPServer) recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				log.Printf("request panic method=%s path=%s error=%v", r.Method, r.URL.Path, recovered)
				writeError(w, r, errors.New("internal request failure"))
			}
		}()
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

func readJSON(w http.ResponseWriter, r *http.Request, target any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 1024*1024)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return invalid("invalid_json", "request body must be valid JSON: "+err.Error())
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return invalid("invalid_json", "request body must contain one JSON value")
	}
	return nil
}

func readOptionalJSON(w http.ResponseWriter, r *http.Request, target any) error {
	if r.Body == nil {
		return nil
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64*1024)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return invalid("invalid_json", "request body must be valid JSON: "+err.Error())
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return invalid("invalid_json", "request body must contain one JSON value")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, r *http.Request, err error) {
	fault := &Fault{Status: http.StatusInternalServerError, Code: "internal_error", Message: "internal service error"}
	if errors.As(err, &fault) {
		// Keep the typed and deliberately bounded public failure.
	} else {
		log.Printf("internal error: %v", err)
	}
	if fault.Status < 400 || fault.Status > 599 {
		fault.Status = http.StatusInternalServerError
	}
	lang, message := fileErrorCopy(r, *fault)
	w.Header().Set("Content-Language", lang)
	w.Header().Add("Vary", "Accept-Language")
	writeJSON(w, fault.Status, map[string]any{"error": map[string]any{"code": fault.Code, "message": message}})
}

func ParseOrigins(raw string) map[string]bool {
	result := map[string]bool{}
	for _, origin := range strings.Split(raw, ",") {
		if trimmed := strings.TrimSpace(origin); trimmed != "" {
			result[trimmed] = true
		}
	}
	return result
}

func RequestTimeout(next http.Handler, timeout time.Duration) http.Handler {
	return http.TimeoutHandler(next, timeout, fmt.Sprintf(`{"error":{"code":"request_timeout","message":"request exceeded %s"}}`, timeout))
}
