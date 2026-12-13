package push

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
)

const maxRequestBodyBytes = 1 << 20 // 1 MiB

type HTTPServer struct {
	Service        *Service
	Auth           *Authenticator
	AllowedOrigins map[string]bool
}

func ParseOrigins(raw string) map[string]bool {
	out := map[string]bool{}
	for _, item := range strings.Split(raw, ",") {
		item = strings.TrimSpace(item)
		if item != "" {
			out[item] = true
		}
	}
	return out
}

func (s *HTTPServer) Handler() http.Handler {
	mux := http.NewServeMux()

	// Health probes
	mux.HandleFunc("GET /healthz", s.healthLive)
	mux.HandleFunc("GET /health/live", s.healthLive)
	mux.HandleFunc("GET /readyz", s.healthReady)
	mux.HandleFunc("GET /health/ready", s.healthReady)

	// User device registration & presence
	mux.Handle("POST /v1/devices/register", s.userRoute(s.registerDevice))
	mux.Handle("POST /v1/devices/{deviceId}/heartbeat", s.userRoute(s.heartbeatDevice))
	mux.Handle("DELETE /v1/devices/{deviceId}", s.userRoute(s.unregisterDevice))

	// Business backend messaging
	mux.Handle("POST /v1/messages", s.serviceRoute(s.sendMessage))
	mux.Handle("GET /v1/messages/{messageId}", s.serviceRoute(s.getMessage))

	// Platform operations admin console
	mux.Handle("GET /v1/admin/apps", s.adminRoute(false, s.adminListApps))
	mux.Handle("POST /v1/admin/apps", s.adminRoute(true, s.adminCreateApp))
	mux.Handle("PATCH /v1/admin/apps/{appId}", s.adminRoute(true, s.adminUpdateApp))
	mux.Handle("POST /v1/admin/apps/{appId}/rotate-key", s.adminRoute(true, s.adminRotateAppKey))
	mux.Handle("GET /v1/admin/apps/{appId}/channels", s.adminRoute(false, s.adminListChannels))
	mux.Handle("PUT /v1/admin/apps/{appId}/channels/{channel}", s.adminRoute(true, s.adminUpsertChannel))
	mux.Handle("GET /v1/admin/apps/{appId}/templates", s.adminRoute(false, s.adminListTemplates))
	mux.Handle("POST /v1/admin/apps/{appId}/templates", s.adminRoute(true, s.adminPostTemplate))
	mux.Handle("PUT /v1/admin/apps/{appId}/templates/{templateCode}/{channel}", s.adminRoute(true, s.adminUpsertTemplate))
	mux.Handle("DELETE /v1/admin/apps/{appId}/templates/{templateCode}/{channel}", s.adminRoute(true, s.adminDeleteTemplate))
	mux.Handle("POST /v1/admin/apps/{appId}/test-send", s.adminRoute(true, s.adminTestSend))
	mux.Handle("GET /v1/admin/deliveries", s.adminRoute(false, s.adminListDeliveries))
	mux.Handle("GET /v1/admin/devices", s.adminRoute(false, s.adminListDevices))

	return s.recover(s.cors(mux))
}

type authedHandler func(http.ResponseWriter, *http.Request, Principal) error

func (s *HTTPServer) userRoute(h authedHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, err := s.Auth.AuthenticateUser(r)
		if err == nil {
			err = h(w, r, p)
		}
		if err != nil {
			writeError(w, err)
		}
	})
}

func (s *HTTPServer) serviceRoute(h authedHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, err := s.Auth.AuthenticateService(r)
		if err == nil {
			err = h(w, r, p)
		}
		if err != nil {
			writeError(w, err)
		}
	})
}

func (s *HTTPServer) adminRoute(requireWrite bool, h authedHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, err := s.Auth.AuthenticateAdmin(r, requireWrite)
		if err == nil {
			err = h(w, r, p)
		}
		if err != nil {
			writeError(w, err)
		}
	})
}

func (s *HTTPServer) healthLive(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"service": "push-service",
		"backend": s.Service.Store().Backend(),
	})
}

func (s *HTTPServer) healthReady(w http.ResponseWriter, r *http.Request) {
	if err := s.Service.Store().Ping(r.Context()); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"status":  "not_ready",
			"service": "push-service",
			"error":   "database unavailable",
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ready",
		"service": "push-service",
		"backend": s.Service.Store().Backend(),
	})
}

// --- User Device Handlers ---

func (s *HTTPServer) registerDevice(w http.ResponseWriter, r *http.Request, p Principal) error {
	var input RegisterDeviceInput
	if err := decodeJSON(r, &input); err != nil {
		return err
	}
	device, err := s.Service.RegisterDevice(r.Context(), p.ID, input)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"device": device})
	return nil
}

func (s *HTTPServer) heartbeatDevice(w http.ResponseWriter, r *http.Request, p Principal) error {
	deviceID := r.PathValue("deviceId")
	appID := strings.TrimSpace(r.URL.Query().Get("app_id"))
	if appID == "" && r.ContentLength != 0 {
		var body struct {
			AppID string `json:"app_id"`
		}
		if err := decodeOptionalJSON(r, &body); err != nil {
			return err
		}
		appID = strings.TrimSpace(body.AppID)
	}
	updated, err := s.Service.HeartbeatDevice(r.Context(), p.ID, appID, deviceID)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"updated": updated})
	return nil
}

func (s *HTTPServer) unregisterDevice(w http.ResponseWriter, r *http.Request, p Principal) error {
	deviceID := r.PathValue("deviceId")
	appID := strings.TrimSpace(r.URL.Query().Get("app_id"))
	if appID == "" && r.ContentLength != 0 {
		var body struct {
			AppID string `json:"app_id"`
		}
		if err := decodeOptionalJSON(r, &body); err != nil {
			return err
		}
		appID = strings.TrimSpace(body.AppID)
	}
	unregistered, err := s.Service.UnregisterDevice(r.Context(), p.ID, appID, deviceID)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"unregistered": unregistered})
	return nil
}

// --- Business Messaging Handlers ---

func (s *HTTPServer) sendMessage(w http.ResponseWriter, r *http.Request, p Principal) error {
	var input SendMessageInput
	if err := decodeJSON(r, &input); err != nil {
		return err
	}
	if headerKey := strings.TrimSpace(r.Header.Get("Idempotency-Key")); headerKey != "" && input.IdempotencyKey == "" {
		input.IdempotencyKey = headerKey
	}
	resp, created, err := s.Service.SendMessage(r.Context(), p, input)
	if err != nil {
		return err
	}
	status := http.StatusCreated
	if !created {
		status = http.StatusOK
	}
	writeJSON(w, status, resp)
	return nil
}

func (s *HTTPServer) getMessage(w http.ResponseWriter, r *http.Request, p Principal) error {
	resp, err := s.Service.GetMessage(r.Context(), p, r.PathValue("messageId"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, resp)
	return nil
}

// --- Admin Handlers ---

func (s *HTTPServer) adminListApps(w http.ResponseWriter, r *http.Request, _ Principal) error {
	apps, err := s.Service.ListApps(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"apps": apps})
	return nil
}

func (s *HTTPServer) adminCreateApp(w http.ResponseWriter, r *http.Request, _ Principal) error {
	var input CreateAppInput
	if err := decodeJSON(r, &input); err != nil {
		return err
	}
	res, err := s.Service.CreateApp(r.Context(), input)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, res)
	return nil
}

func (s *HTTPServer) adminUpdateApp(w http.ResponseWriter, r *http.Request, _ Principal) error {
	var input UpdateAppInput
	if err := decodeJSON(r, &input); err != nil {
		return err
	}
	app, err := s.Service.UpdateApp(r.Context(), r.PathValue("appId"), input)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"app": app})
	return nil
}

func (s *HTTPServer) adminRotateAppKey(w http.ResponseWriter, r *http.Request, _ Principal) error {
	res, err := s.Service.RotateAppKey(r.Context(), r.PathValue("appId"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, res)
	return nil
}

func (s *HTTPServer) adminListChannels(w http.ResponseWriter, r *http.Request, _ Principal) error {
	channels, err := s.Service.ListAppChannels(r.Context(), r.PathValue("appId"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"channels": channels})
	return nil
}

func (s *HTTPServer) adminUpsertChannel(w http.ResponseWriter, r *http.Request, _ Principal) error {
	var input UpsertChannelInput
	if err := decodeJSON(r, &input); err != nil {
		return err
	}
	ch, err := s.Service.UpsertAppChannel(r.Context(), r.PathValue("appId"), Channel(strings.ToLower(r.PathValue("channel"))), input)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"channel": ch})
	return nil
}

func (s *HTTPServer) adminListTemplates(w http.ResponseWriter, r *http.Request, _ Principal) error {
	templates, err := s.Service.ListTemplates(r.Context(), r.PathValue("appId"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"templates": templates})
	return nil
}

func (s *HTTPServer) adminPostTemplate(w http.ResponseWriter, r *http.Request, _ Principal) error {
	var body struct {
		TemplateCode       string  `json:"template_code"`
		Channel            Channel `json:"channel"`
		ExternalTemplateID string  `json:"external_template_id"`
		ChannelID          string  `json:"channel_id"`
		Description        string  `json:"description"`
	}
	if err := decodeJSON(r, &body); err != nil {
		return err
	}
	tpl, err := s.Service.UpsertTemplate(r.Context(), r.PathValue("appId"), body.TemplateCode, Channel(strings.ToLower(string(body.Channel))), UpsertTemplateInput{
		ExternalTemplateID: body.ExternalTemplateID,
		ChannelID:          body.ChannelID,
		Description:        body.Description,
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"template": tpl})
	return nil
}

func (s *HTTPServer) adminUpsertTemplate(w http.ResponseWriter, r *http.Request, _ Principal) error {
	var input UpsertTemplateInput
	if err := decodeJSON(r, &input); err != nil {
		return err
	}
	tpl, err := s.Service.UpsertTemplate(r.Context(), r.PathValue("appId"), r.PathValue("templateCode"), Channel(strings.ToLower(r.PathValue("channel"))), input)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"template": tpl})
	return nil
}

func (s *HTTPServer) adminDeleteTemplate(w http.ResponseWriter, r *http.Request, _ Principal) error {
	if err := s.Service.DeleteTemplate(r.Context(), r.PathValue("appId"), r.PathValue("templateCode"), Channel(strings.ToLower(r.PathValue("channel")))); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "deleted"})
	return nil
}

func (s *HTTPServer) adminTestSend(w http.ResponseWriter, r *http.Request, p Principal) error {
	var input SendMessageInput
	if err := decodeJSON(r, &input); err != nil {
		return err
	}
	input.AppID = r.PathValue("appId")
	if input.Priority == "" {
		input.Priority = PriorityHigh
	}
	resp, _, err := s.Service.SendMessage(r.Context(), p, input)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, resp)
	return nil
}

func (s *HTTPServer) adminListDeliveries(w http.ResponseWriter, r *http.Request, _ Principal) error {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	deliveries, err := s.Service.ListDeliveries(r.Context(), DeliveryListFilter{
		AppID:     strings.TrimSpace(q.Get("app_id")),
		MessageID: strings.TrimSpace(q.Get("message_id")),
		UserID:    strings.TrimSpace(q.Get("user_id")),
		Channel:   Channel(strings.ToLower(strings.TrimSpace(q.Get("channel")))),
		Status:    DeliveryStatus(strings.ToLower(strings.TrimSpace(q.Get("status")))),
		Limit:     limit,
		Offset:    offset,
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"deliveries": deliveries})
	return nil
}

func (s *HTTPServer) adminListDevices(w http.ResponseWriter, r *http.Request, _ Principal) error {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	activeOnly := strings.EqualFold(q.Get("active"), "true")
	devices, err := s.Service.ListDevices(r.Context(), DeviceListFilter{
		AppID:      strings.TrimSpace(q.Get("app_id")),
		UserID:     strings.TrimSpace(q.Get("user_id")),
		DeviceID:   strings.TrimSpace(q.Get("device_id")),
		ActiveOnly: activeOnly,
		Limit:      limit,
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": devices})
	return nil
}

// --- Middleware & Helpers ---

func (s *HTTPServer) recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				log.Printf("ERROR push-service panic on %s %s: %v", r.Method, r.URL.Path, rec)
				writeError(w, &Fault{Status: http.StatusInternalServerError, Code: "internal_error", Message: "internal server error"})
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (s *HTTPServer) cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" && (s.AllowedOrigins["*"] || s.AllowedOrigins[origin]) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Idempotency-Key, X-Push-App-Key")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func decodeJSON(r *http.Request, target any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, maxRequestBodyBytes))
	if err := dec.Decode(target); err != nil {
		return &Fault{Status: http.StatusBadRequest, Code: "invalid_json", Message: "request body must be valid JSON"}
	}
	return nil
}

func decodeOptionalJSON(r *http.Request, target any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, maxRequestBodyBytes))
	err := dec.Decode(target)
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err != nil {
		return &Fault{Status: http.StatusBadRequest, Code: "invalid_json", Message: "request body must be valid JSON"}
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, err error) {
	var fault *Fault
	if errors.As(err, &fault) {
		writeJSON(w, fault.Status, map[string]any{
			"error": map[string]any{
				"code":    fault.Code,
				"message": fault.Message,
			},
			"code":    fault.Code,
			"message": fault.Message,
		})
		return
	}
	log.Printf("ERROR push-service unhandled error: %v", err)
	writeJSON(w, http.StatusInternalServerError, map[string]any{
		"error": map[string]any{
			"code":    "internal_error",
			"message": "internal server error",
		},
		"code":    "internal_error",
		"message": "internal server error",
	})
}
