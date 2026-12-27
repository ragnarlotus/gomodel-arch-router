package decisions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"
)

const (
	Path             = "/arch-router/decisions"
	requestLimit     = 1 << 20
	responseLimit    = 1 << 20
	upstreamTimeout  = 12 * time.Second
	unmatchedRoute   = "other"
)

type Question struct {
	Type         string `json:"type"`
	Name         string `json:"name"`
	Instructions string `json:"instructions"`
}

type Request struct {
	Model     string     `json:"model"`
	Input     string     `json:"input"`
	Questions []Question `json:"questions"`
}

type Answer struct {
	Type        string  `json:"type"`
	Name        string  `json:"name"`
	Probability float64 `json:"probability"`
}

type Response struct {
	Answers []Answer `json:"answers"`
}

type Handler struct {
	template       Template
	completionsURL string
	userPathHeader string
	client         *http.Client
}

// NewHandler calls the gateway on its local address with the caller's own
// credentials. Provider resolution, authorization and request logging remain
// GoModel's responsibility. The endpoint must be trusted configuration.
func NewHandler(template Template, completionsURL, userPathHeader string) *Handler {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &Handler{
		template:       template,
		completionsURL: completionsURL,
		userPathHeader: userPathHeader,
		client: &http.Client{
			Transport: transport,
			Timeout:   upstreamTimeout,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, "POST is required")
		return
	}
	body := http.MaxBytesReader(w, r.Body, requestLimit)
	defer body.Close()

	var req Request
	if err := decodeOne(body, &req); err != nil {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			writeError(w, http.StatusRequestEntityTooLarge, "request too large")
		} else {
			writeError(w, http.StatusBadRequest, "invalid Decisions request")
		}
		return
	}
	names, err := validate(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	start := time.Now()
	selected, requestID, err := h.selectRoute(r, req, names)
	if err != nil {
		code := http.StatusBadGateway
		var upstream *upstreamError
		var network net.Error
		switch {
		case errors.Is(err, context.DeadlineExceeded), errors.As(err, &network) && network.Timeout():
			code = http.StatusGatewayTimeout
		case errors.As(err, &upstream):
			switch upstream.status {
			case http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests:
				code = upstream.status
			}
		}
		slog.Warn("arch-router decision failed", "status", code, "upstream_request_id", requestID,
			"elapsed_ms", time.Since(start).Milliseconds())
		writeError(w, code, "routing inference failed")
		return
	}

	answers := make([]Answer, 0, len(req.Questions))
	for _, q := range req.Questions {
		score := 0.0
		if q.Name == selected {
			score = 1.0
		}
		answers = append(answers, Answer{Type: "predicate", Name: q.Name, Probability: score})
	}
	slog.Info("arch-router decision", "route", selected, "model", req.Model,
		"upstream_request_id", requestID, "elapsed_ms", time.Since(start).Milliseconds())
	writeJSON(w, http.StatusOK, Response{Answers: answers})
}

func validate(req Request) ([]string, error) {
	if strings.TrimSpace(req.Model) == "" || strings.TrimSpace(req.Input) == "" {
		return nil, errors.New("model and input are required")
	}
	if len(req.Questions) == 0 {
		return nil, errors.New("at least one question is required")
	}
	names := make([]string, 0, len(req.Questions)+1)
	seen := map[string]bool{unmatchedRoute: true}
	for _, q := range req.Questions {
		if q.Type != "predicate" {
			return nil, errors.New("only predicate questions are supported")
		}
		if strings.TrimSpace(q.Name) == "" || seen[q.Name] || strings.TrimSpace(q.Instructions) == "" {
			return nil, errors.New("questions must have unique non-reserved names and non-empty instructions")
		}
		seen[q.Name] = true
		names = append(names, q.Name)
	}
	return append(names, unmatchedRoute), nil
}

type upstreamError struct{ status int }

func (e *upstreamError) Error() string { return fmt.Sprintf("upstream HTTP %d", e.status) }

func (h *Handler) selectRoute(r *http.Request, req Request, names []string) (string, string, error) {
	prompt, err := h.template.Prompt(req.Input, req.Questions)
	if err != nil {
		return "", "", err
	}
	payload, err := json.Marshal(completionPayload(req.Model, prompt, names))
	if err != nil {
		return "", "", err
	}
	out, err := http.NewRequestWithContext(r.Context(), http.MethodPost, h.completionsURL, bytes.NewReader(payload))
	if err != nil {
		return "", "", err
	}
	out.Header.Set("Content-Type", "application/json")
	if auth := r.Header.Get("Authorization"); auth != "" {
		out.Header.Set("Authorization", auth)
	}
	if h.userPathHeader != "" {
		if userPath := r.Header.Get(h.userPathHeader); userPath != "" {
			out.Header.Set(h.userPathHeader, userPath)
		}
	}
	res, err := h.client.Do(out)
	if err != nil {
		return "", "", err
	}
	defer res.Body.Close()
	id := res.Header.Get("X-Request-Id")
	if res.StatusCode != http.StatusOK {
		return "", id, &upstreamError{status: res.StatusCode}
	}

	var completion struct {
		Choices []struct {
			Message      message `json:"message"`
			FinishReason string  `json:"finish_reason"`
		} `json:"choices"`
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, responseLimit+1))
	if err != nil {
		return "", id, err
	}
	if len(raw) > responseLimit {
		return "", id, errors.New("upstream response too large")
	}
	if err := json.Unmarshal(raw, &completion); err != nil {
		return "", id, err
	}
	if len(completion.Choices) != 1 || completion.Choices[0].FinishReason != "stop" {
		return "", id, errors.New("missing or incomplete router completion")
	}
	var selection struct {
		Route string `json:"route"`
	}
	dec := json.NewDecoder(strings.NewReader(completion.Choices[0].Message.Content))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&selection); err != nil {
		return "", id, err
	}
	if err := requireEOF(dec); err != nil {
		return "", id, err
	}
	for _, name := range names {
		if name == selection.Route {
			return name, id, nil
		}
	}
	return "", id, errors.New("router selected an unknown route")
}

func completionPayload(model, prompt string, names []string) map[string]any {
	return map[string]any{
		"model":          model,
		"messages":       []message{{Role: "user", Content: prompt}},
		"temperature":    0,
		"top_k":          20,
		"top_p":          0.8,
		"min_p":          0,
		"repeat_penalty": 1.1,
		"max_tokens":     64,
		"seed":           42,
		"cache_prompt":   true,
		"stream":         false,
		"response_format": map[string]any{
			"type": "json_schema",
			"json_schema": map[string]any{
				"name": "routing",
				"strict": true,
				"schema": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"route": map[string]any{"type": "string", "enum": names},
					},
					"required":             []string{"route"},
					"additionalProperties": false,
				},
			},
		},
	}
}

func decodeOne(r io.Reader, dst any) error {
	dec := json.NewDecoder(r)
	if err := dec.Decode(dst); err != nil {
		return err
	}
	return requireEOF(dec)
}

func requireEOF(dec *json.Decoder) error {
	var extra any
	err := dec.Decode(&extra)
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err != nil {
		return err
	}
	return errors.New("expected exactly one JSON value")
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		slog.Warn("failed to write arch-router response", "error", err)
	}
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"message": message}})
}
