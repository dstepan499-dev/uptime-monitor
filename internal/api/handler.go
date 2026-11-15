package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/dstepan499-dev/uptime-monitor/internal/pinger"
	"github.com/dstepan499-dev/uptime-monitor/internal/repository"
)

type websiteRepository interface {
	GetAllWebsites(context.Context) ([]repository.Website, error)
	GetWebsiteByID(context.Context, int) (*repository.Website, error)
	GetWebsiteStats(context.Context, int) (*repository.WebsiteStats, error)
	CreateWebsite(context.Context, *repository.Website) error
	UpdateWebsite(context.Context, *repository.Website) error
	SetWebsiteActive(context.Context, int, bool) error
	DeleteWebsite(context.Context, int) error
	GetCheckLogs(context.Context, int, int) ([]repository.CheckLog, error)
}

type Server struct {
	repo   websiteRepository
	engine *pinger.Engine
}

func NewServer(repo *repository.Repository, engine *pinger.Engine) *Server {
	return &Server{
		repo:   repo,
		engine: engine,
	}
}

func (s *Server) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/v1/websites", s.handleWebsites)
	mux.HandleFunc("/api/v1/websites/", s.handleWebsiteByID)
	mux.HandleFunc("/healthz", s.handleHealthCheck)
	mux.HandleFunc("/", s.handleDashboard)
}

func jsonResponse(w http.ResponseWriter, status int, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if data != nil {
		_ = json.NewEncoder(w).Encode(data)
	}
}

func jsonError(w http.ResponseWriter, status int, message string) {
	if status == http.StatusInternalServerError {
		log.Printf("[API] %s", message)
		message = "Internal server error"
	}
	jsonResponse(w, status, map[string]string{"error": message})
}

func decodeWebsite(w http.ResponseWriter, r *http.Request, site *repository.Website) error {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return fmt.Errorf("Content-Type must be application/json")
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(site); err != nil {
		return fmt.Errorf("invalid JSON body")
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("expected one JSON object")
	}
	site.Name, site.URL = strings.TrimSpace(site.Name), strings.TrimSpace(site.URL)
	site.RequiredKeyword = strings.TrimSpace(site.RequiredKeyword)
	site.ForbiddenKeyword = strings.TrimSpace(site.ForbiddenKeyword)
	if len(site.RequiredKeyword) > 512 || len(site.ForbiddenKeyword) > 512 {
		return fmt.Errorf("content keywords must not exceed 512 bytes")
	}
	if site.RequiredKeyword != "" && strings.EqualFold(site.RequiredKeyword, site.ForbiddenKeyword) {
		return fmt.Errorf("required and forbidden keywords must differ")
	}
	if site.Name == "" || len(site.Name) > 255 || site.URL == "" || len(site.URL) > 255 {
		return fmt.Errorf("name and URL are required and must not exceed 255 bytes")
	}
	if !strings.Contains(site.URL, ":") {
		site.URL = "https://" + site.URL
	}
	if err := pinger.ValidateURL(site.URL); err != nil {
		return err
	}
	if site.IntervalSeconds == 0 {
		site.IntervalSeconds = 60
	}
	if site.TimeoutSeconds == 0 {
		site.TimeoutSeconds = 5
	}
	if site.IntervalSeconds < 60 || site.IntervalSeconds > 86400 || site.TimeoutSeconds < 1 || site.TimeoutSeconds > 10 {
		return fmt.Errorf("interval must be 60–86400 seconds and timeout 1–10 seconds")
	}
	return nil
}

func (s *Server) handleHealthCheck(w http.ResponseWriter, r *http.Request) {
	jsonResponse(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleWebsites(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		websites, err := s.repo.GetAllWebsites(r.Context())
		if err != nil {
			jsonError(w, http.StatusInternalServerError, err.Error())
			return
		}

		type WebsiteWithStats struct {
			repository.Website
			Stats      *repository.WebsiteStats `json:"stats,omitempty"`
			Confirming bool                     `json:"confirming"`
		}

		result := make([]WebsiteWithStats, 0, len(websites))
		for _, site := range websites {
			stats, _ := s.repo.GetWebsiteStats(r.Context(), site.ID)
			result = append(result, WebsiteWithStats{
				Website:    site,
				Stats:      stats,
				Confirming: s.engine.IsConfirming(site.ID),
			})
		}
		jsonResponse(w, http.StatusOK, result)

	case http.MethodPost:
		var req repository.Website
		if err := decodeWebsite(w, r, &req); err != nil {
			jsonError(w, http.StatusBadRequest, err.Error())
			return
		}

		if err := s.repo.CreateWebsite(r.Context(), &req); err != nil {
			if errors.Is(err, repository.ErrMonitorLimit) {
				jsonError(w, http.StatusConflict, "Monitor limit reached")
				return
			}
			jsonError(w, http.StatusInternalServerError, err.Error())
			return
		}

		// Trigger immediate initial check asynchronously
		initialSite := req
		ownerContext := context.WithoutCancel(r.Context())
		go func() {
			ctx, cancel := context.WithTimeout(ownerContext, 45*time.Second)
			defer cancel()
			s.engine.CheckAndSave(ctx, &initialSite)
		}()

		jsonResponse(w, http.StatusCreated, req)

	default:
		jsonError(w, http.StatusMethodNotAllowed, "Method not allowed")
	}
}

func (s *Server) handleWebsiteByID(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/websites/")
	parts := strings.Split(strings.Trim(path, "/"), "/")

	if len(parts) == 0 || parts[0] == "" {
		jsonError(w, http.StatusBadRequest, "Website ID is required")
		return
	}

	id, err := strconv.Atoi(parts[0])
	if err != nil || id <= 0 || len(parts) > 2 {
		jsonError(w, http.StatusBadRequest, "Invalid website ID")
		return
	}
	// Authorize every subresource before reading logs, mutating or checking.
	site, err := s.repo.GetWebsiteByID(r.Context(), id)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "Could not load website")
		return
	}
	if site == nil {
		jsonError(w, http.StatusNotFound, "Website not found")
		return
	}

	// Route sub-resources: /api/v1/websites/{id}/logs or /api/v1/websites/{id}/check
	if len(parts) > 1 {
		subResource := parts[1]
		switch subResource {
		case "logs":
			s.handleWebsiteLogs(w, r, id)
			return
		case "check":
			s.handleWebsiteCheck(w, r, id)
			return
		case "monitoring":
			s.handleWebsiteMonitoring(w, r, id)
			return
		default:
			jsonError(w, http.StatusNotFound, "Endpoint not found")
			return
		}
	}

	switch r.Method {
	case http.MethodGet:
		site, err := s.repo.GetWebsiteByID(r.Context(), id)
		if err != nil {
			jsonError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if site == nil {
			jsonError(w, http.StatusNotFound, "Website not found")
			return
		}
		stats, _ := s.repo.GetWebsiteStats(r.Context(), id)
		jsonResponse(w, http.StatusOK, map[string]interface{}{
			"website": site,
			"stats":   stats,
		})

	case http.MethodPut:
		var req repository.Website
		if err := decodeWebsite(w, r, &req); err != nil {
			jsonError(w, http.StatusBadRequest, err.Error())
			return
		}
		req.ID = id
		if err := s.repo.UpdateWebsite(r.Context(), &req); err != nil {
			jsonError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.engine.ResetNotificationState(id)
		jsonResponse(w, http.StatusOK, map[string]string{"message": "Website updated"})

	case http.MethodDelete:
		if err := s.repo.DeleteWebsite(r.Context(), id); err != nil {
			jsonError(w, http.StatusInternalServerError, err.Error())
			return
		}
		jsonResponse(w, http.StatusOK, map[string]string{"message": "Website deleted"})

	default:
		jsonError(w, http.StatusMethodNotAllowed, "Method not allowed")
	}
}

func (s *Server) handleWebsiteMonitoring(w http.ResponseWriter, r *http.Request, id int) {
	if r.Method != http.MethodPatch {
		w.Header().Set("Allow", http.MethodPatch)
		jsonError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		jsonError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
		return
	}
	var req struct {
		IsActive *bool `json:"is_active"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil || req.IsActive == nil {
		jsonError(w, http.StatusBadRequest, "is_active must be a boolean")
		return
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		jsonError(w, http.StatusBadRequest, "expected one JSON object")
		return
	}
	if err := s.repo.SetWebsiteActive(r.Context(), id, *req.IsActive); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			jsonError(w, http.StatusNotFound, "Website not found")
		} else {
			jsonError(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	s.engine.ResetNotificationState(id)
	jsonResponse(w, http.StatusOK, map[string]bool{"is_active": *req.IsActive})
}

func (s *Server) handleWebsiteLogs(w http.ResponseWriter, r *http.Request, websiteID int) {
	if r.Method != http.MethodGet {
		jsonError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	limit := 50
	if l := r.URL.Query().Get("limit"); l != "" {
		if parsedLimit, err := strconv.Atoi(l); err == nil && parsedLimit > 0 && parsedLimit <= 500 {
			limit = parsedLimit
		} else {
			jsonError(w, http.StatusBadRequest, "Limit must be between 1 and 500")
			return
		}
	}

	logs, err := s.repo.GetCheckLogs(r.Context(), websiteID, limit)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, err.Error())
		return
	}
	jsonResponse(w, http.StatusOK, logs)
}

func (s *Server) handleWebsiteCheck(w http.ResponseWriter, r *http.Request, websiteID int) {
	if r.Method != http.MethodPost {
		jsonError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	site, err := s.repo.GetWebsiteByID(r.Context(), websiteID)
	if err != nil || site == nil {
		jsonError(w, http.StatusNotFound, "Website not found")
		return
	}

	res := s.engine.CheckAndSave(r.Context(), site)
	jsonResponse(w, http.StatusOK, res)
}
