// Package server provides the main HTTP server for vsearch.
package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/vsearch/vsearch/internal/config"
	"github.com/vsearch/vsearch/internal/faiss"
)

// Server is the main HTTP server.
type Server struct {
	cfg    *config.Config
	faiss  *faiss.Client
	mux    *http.ServeMux
	server *http.Server
}

// New creates a new server.
func New(cfg *config.Config) *Server {
	s := &Server{
		cfg:   cfg,
		faiss: faiss.NewClient(&cfg.FAISS),
		mux:   http.NewServeMux(),
	}

	s.routes()

	s.server = &http.Server{
		Addr:         cfg.Server.Addr(),
		Handler:      s.mux,
		ReadTimeout:  time.Duration(cfg.Server.ReadTimeoutMs) * time.Millisecond,
		WriteTimeout: time.Duration(cfg.Server.WriteTimeoutMs) * time.Millisecond,
	}

	return s
}

// routes registers HTTP handlers.
func (s *Server) routes() {
	s.mux.HandleFunc("GET /health", s.handleHealth)
	s.mux.HandleFunc("POST /v1/search", s.handleSearch)
	s.mux.HandleFunc("POST /v1/vectors", s.handleAddVectors)
	s.mux.HandleFunc("POST /v1/train", s.handleTrain)
}

// Run starts the server and blocks until shutdown.
func (s *Server) Run(ctx context.Context) error {
	errCh := make(chan error, 1)

	go func() {
		slog.Info("starting server", "addr", s.cfg.Server.Addr())
		if err := s.server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return s.server.Shutdown(shutdownCtx)
	}
}

// SearchRequest is the API request for vector search.
type SearchRequest struct {
	Vectors [][]float32 `json:"vectors"`
	K       int         `json:"k"`
}

// SearchResponse is the API response for vector search.
type SearchResponse struct {
	Results   [][]SearchResult `json:"results"`
	LatencyMs float64          `json:"latency_ms"`
}

// SearchResult is a single search result.
type SearchResult struct {
	ID       string  `json:"id"`
	Distance float32 `json:"distance"`
}

// AddVectorsRequest is the API request for adding vectors.
type AddVectorsRequest struct {
	Vectors [][]float32 `json:"vectors"`
	IDs     []string    `json:"ids"`
}

// AddVectorsResponse is the API response for adding vectors.
type AddVectorsResponse struct {
	Count int `json:"count"`
}

// TrainRequest is the API request for training.
type TrainRequest struct {
	Vectors [][]float32 `json:"vectors"`
}

// HealthResponse is the API response for health check.
type HealthResponse struct {
	Status string       `json:"status"`
	FAISS  *FAISSHealth `json:"faiss,omitempty"`
}

// FAISSHealth is the FAISS service health.
type FAISSHealth struct {
	Status    string `json:"status"`
	IndexSize int    `json:"index_size"`
	IsTrained bool   `json:"is_trained"`
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	resp := HealthResponse{Status: "ok"}

	// Check FAISS health
	faissHealth, err := s.faiss.Health(r.Context())
	if err != nil {
		resp.FAISS = &FAISSHealth{Status: "unhealthy"}
	} else {
		resp.FAISS = &FAISSHealth{
			Status:    faissHealth.Status,
			IndexSize: faissHealth.IndexSize,
			IsTrained: faissHealth.IsTrained,
		}
	}

	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	var req SearchRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if len(req.Vectors) == 0 {
		writeError(w, http.StatusBadRequest, "vectors required")
		return
	}
	if req.K <= 0 {
		req.K = 10
	}

	start := time.Now()
	result, err := s.faiss.Search(r.Context(), req.Vectors, req.K)
	if err != nil {
		slog.Error("search failed", "error", err)
		writeError(w, http.StatusInternalServerError, "search failed")
		return
	}

	resp := SearchResponse{
		Results:   make([][]SearchResult, len(result.Results)),
		LatencyMs: float64(time.Since(start).Microseconds()) / 1000,
	}

	for i, row := range result.Results {
		resp.Results[i] = make([]SearchResult, len(row))
		for j, r := range row {
			resp.Results[i][j] = SearchResult{ID: r.ID, Distance: r.Distance}
		}
	}

	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleAddVectors(w http.ResponseWriter, r *http.Request) {
	var req AddVectorsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if len(req.Vectors) == 0 {
		writeError(w, http.StatusBadRequest, "vectors required")
		return
	}
	if len(req.Vectors) != len(req.IDs) {
		writeError(w, http.StatusBadRequest, "vectors and ids count mismatch")
		return
	}

	result, err := s.faiss.Add(r.Context(), req.Vectors, req.IDs)
	if err != nil {
		slog.Error("add vectors failed", "error", err)
		writeError(w, http.StatusInternalServerError, "add failed")
		return
	}

	writeJSON(w, http.StatusOK, AddVectorsResponse{Count: result.Count})
}

func (s *Server) handleTrain(w http.ResponseWriter, r *http.Request) {
	var req TrainRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if len(req.Vectors) == 0 {
		writeError(w, http.StatusBadRequest, "vectors required")
		return
	}

	if err := s.faiss.Train(r.Context(), req.Vectors); err != nil {
		slog.Error("train failed", "error", err)
		writeError(w, http.StatusInternalServerError, "train failed")
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "trained"})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}
