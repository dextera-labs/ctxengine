// Package faiss provides an HTTP client for the FAISS-GPU service.
package faiss

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/vsearch/vsearch/internal/config"
)

// Client communicates with the FAISS-GPU service.
type Client struct {
	baseURL    string
	httpClient *http.Client
	cfg        *config.FAISSConfig
}

// NewClient creates a new FAISS client.
func NewClient(cfg *config.FAISSConfig) *Client {
	return &Client{
		baseURL: cfg.Addr(),
		httpClient: &http.Client{
			Timeout: time.Duration(cfg.RequestTimeoutMs) * time.Millisecond,
		},
		cfg: cfg,
	}
}

// SearchRequest represents a search query.
type SearchRequest struct {
	Vectors [][]float32 `json:"vectors"`
	K       int         `json:"k"`
}

// SearchResult represents a single search result.
type SearchResult struct {
	ID       string  `json:"id"`
	Distance float32 `json:"distance"`
}

// SearchResponse represents the search response.
type SearchResponse struct {
	Results   [][]SearchResult `json:"results"`
	LatencyMs float64          `json:"latency_ms"`
}

// AddRequest represents an add vectors request.
type AddRequest struct {
	Vectors [][]float32 `json:"vectors"`
	IDs     []string    `json:"ids"`
}

// AddResponse represents the add response.
type AddResponse struct {
	Count int `json:"count"`
}

// TrainRequest represents a train request.
type TrainRequest struct {
	Vectors [][]float32 `json:"vectors"`
}

// HealthResponse represents the health check response.
type HealthResponse struct {
	Status    string `json:"status"`
	IndexSize int    `json:"index_size"`
	IsTrained bool   `json:"is_trained"`
	Dimension int    `json:"dimension"`
}

// Search performs a nearest neighbor search.
func (c *Client) Search(ctx context.Context, vectors [][]float32, k int) (*SearchResponse, error) {
	req := SearchRequest{Vectors: vectors, K: k}
	var resp SearchResponse
	if err := c.doJSON(ctx, http.MethodPost, "/search", req, &resp); err != nil {
		return nil, fmt.Errorf("search: %w", err)
	}
	return &resp, nil
}

// Add adds vectors to the index.
func (c *Client) Add(ctx context.Context, vectors [][]float32, ids []string) (*AddResponse, error) {
	req := AddRequest{Vectors: vectors, IDs: ids}
	var resp AddResponse
	if err := c.doJSON(ctx, http.MethodPost, "/add", req, &resp); err != nil {
		return nil, fmt.Errorf("add: %w", err)
	}
	return &resp, nil
}

// Train trains the index with representative vectors.
func (c *Client) Train(ctx context.Context, vectors [][]float32) error {
	req := TrainRequest{Vectors: vectors}
	var resp map[string]any
	if err := c.doJSON(ctx, http.MethodPost, "/train", req, &resp); err != nil {
		return fmt.Errorf("train: %w", err)
	}
	return nil
}

// Health checks the health of the FAISS service.
func (c *Client) Health(ctx context.Context) (*HealthResponse, error) {
	var resp HealthResponse
	if err := c.doJSON(ctx, http.MethodGet, "/health", nil, &resp); err != nil {
		return nil, fmt.Errorf("health: %w", err)
	}
	return &resp, nil
}

// doJSON performs an HTTP request with JSON body and response.
func (c *Client) doJSON(ctx context.Context, method, path string, body any, result any) error {
	var bodyReader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("marshal request: %w", err)
		}
		bodyReader = bytes.NewReader(data)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}

	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	var resp *http.Response
	var lastErr error

	for attempt := 0; attempt <= c.cfg.MaxRetries; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(c.cfg.RetryBackoffMs*attempt) * time.Millisecond)
		}

		resp, lastErr = c.httpClient.Do(req)
		if lastErr == nil && resp.StatusCode < 500 {
			break
		}
		if resp != nil {
			resp.Body.Close()
		}
	}

	if lastErr != nil {
		return fmt.Errorf("http request: %w", lastErr)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("http %d: %s", resp.StatusCode, string(body))
	}

	if result != nil {
		if err := json.NewDecoder(resp.Body).Decode(result); err != nil {
			return fmt.Errorf("decode response: %w", err)
		}
	}

	return nil
}
