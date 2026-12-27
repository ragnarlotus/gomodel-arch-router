package decisions

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

const sampleREADME = `TASK_INSTRUCTION = """
<routes>{routes}</routes>
<conversation>{conversation}</conversation>
"""
FORMAT_PROMPT = """
Return JSON.
"""`

const sampleRequest = `{"model":"router-provider/arch-router","input":"Genera una gráfica interactiva","questions":[{"type":"predicate","name":"route_0","instructions":"Programming"},{"type":"predicate","name":"route_1","instructions":"Visualization"}]}`

func templateForTest(t *testing.T) Template {
	t.Helper()
	p, err := ParseTemplate(sampleREADME)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestParseTemplate(t *testing.T) {
	if _, err := ParseTemplate("README without template"); err == nil {
		t.Fatal("expected an error for missing prompt")
	}
	template := templateForTest(t)
	prompt, err := template.Prompt("User {routes}", []Question{
		{Name: "route_0", Instructions: "Condition with {conversation}"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"name":"route_0"`,
		`"description":"Condition with {conversation}"`,
		`"content":"User {routes}"`,
		"Return JSON.",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt missing %q: %s", want, prompt)
		}
	}
}

func TestHandlerRoutes(t *testing.T) {
	tests := []struct {
		name      string
		selection string
		finish    string
		wantCode  int
		scores    []float64
	}{
		{"selected", `{"route":"route_1"}`, "stop", 200, []float64{0, 1}},
		{"other", `{"route":"other"}`, "stop", 200, []float64{0, 0}},
		{"unknown", `{"route":"unknown"}`, "stop", 502, nil},
		{"invalid JSON", `{'route':'route_1'}`, "stop", 502, nil},
		{"truncated", `{"route":"route_1"}`, "length", 502, nil},
		{"extra field", `{"route":"route_1","extra":true}`, "stop", 502, nil},
		{"multiple JSON values", `{"route":"route_1"}{"route":"route_0"}`, "stop", 502, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			template := templateForTest(t)
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/chat/completions" || r.Method != http.MethodPost {
					t.Errorf("unexpected upstream route: %s %s", r.Method, r.URL.Path)
				}
				if got := r.Header.Get("Authorization"); got != "Bearer test-caller" {
					t.Errorf("authorization not preserved: %q", got)
				}
				if got := r.Header.Get("X-GoModel-User-Path"); got != "/home/test" {
					t.Errorf("user path not preserved: %q", got)
				}
				var payload map[string]any
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Errorf("invalid outbound JSON: %v", err)
					w.WriteHeader(400)
					return
				}
				for key, want := range map[string]any{
					"model": "router-provider/arch-router", "temperature": float64(0),
					"top_k": float64(20), "top_p": 0.8, "min_p": float64(0), "repeat_penalty": 1.1,
					"max_tokens": float64(64), "seed": float64(42), "cache_prompt": true, "stream": false,
				} {
					if !reflect.DeepEqual(payload[key], want) {
						t.Errorf("%s = %v, want %v", key, payload[key], want)
					}
				}
				var check struct {
					Messages []message `json:"messages"`
					ResponseFormat struct {
						Type string `json:"type"`
						JSONSchema struct {
							Strict bool `json:"strict"`
							Schema struct {
								Properties map[string]struct {
									Enum []string `json:"enum"`
								} `json:"properties"`
							} `json:"schema"`
						} `json:"json_schema"`
					} `json:"response_format"`
				}
				raw, _ := json.Marshal(payload)
				if err := json.Unmarshal(raw, &check); err != nil {
					t.Errorf("missing structured payload: %v", err)
				}
				if len(check.Messages) != 1 || check.Messages[0].Role != "user" ||
					!strings.Contains(check.Messages[0].Content, "Genera una gráfica interactiva") {
					t.Errorf("incorrect prompt: %+v", check.Messages)
				}
				if check.ResponseFormat.Type != "json_schema" || !check.ResponseFormat.JSONSchema.Strict ||
					!reflect.DeepEqual(check.ResponseFormat.JSONSchema.Schema.Properties["route"].Enum, []string{"route_0", "route_1", "other"}) {
					t.Errorf("incorrect structured response schema: %+v", check.ResponseFormat)
				}
				w.Header().Set("X-Request-Id", "test-request")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"choices": []any{map[string]any{
						"message": map[string]string{"role": "assistant", "content": tt.selection},
						"finish_reason": tt.finish,
					}},
				})
			}))
			defer upstream.Close()

			h := NewHandler(template, upstream.URL+"/v1/chat/completions", "X-GoModel-User-Path")
			req := httptest.NewRequest(http.MethodPost, Path, strings.NewReader(sampleRequest))
			req.Header.Set("Authorization", "Bearer test-caller")
			req.Header.Set("X-GoModel-User-Path", "/home/test")
			res := httptest.NewRecorder()
			h.ServeHTTP(res, req)
			if res.Code != tt.wantCode {
				t.Fatalf("status = %d, want %d: %s", res.Code, tt.wantCode, res.Body)
			}
			if tt.scores == nil {
				return
			}
			var got Response
			if err := json.Unmarshal(res.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			want := Response{Answers: []Answer{
				{Type: "predicate", Name: "route_0", Probability: tt.scores[0]},
				{Type: "predicate", Name: "route_1", Probability: tt.scores[1]},
			}}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("answers = %+v, want %+v", got, want)
			}
		})
	}
}

func TestHandlerRejectsInvalidRequests(t *testing.T) {
	template := templateForTest(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("invalid input reached inference")
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer upstream.Close()
	h := NewHandler(template, upstream.URL, "")
	for _, tt := range []struct {
		name string
		body string
	}{
		{"invalid JSON", "{"},
		{"no model", strings.Replace(sampleRequest, "router-provider/arch-router", "", 1)},
		{"no input", strings.Replace(sampleRequest, "Genera una gráfica interactiva", "", 1)},
		{"duplicate route", strings.Replace(sampleRequest, "route_1", "route_0", 1)},
		{"reserved route", strings.Replace(sampleRequest, "route_1", "other", 1)},
		{"wrong question type", strings.Replace(sampleRequest, "predicate", "comparison", 1)},
		{"trailing data", sampleRequest + "{}"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			res := httptest.NewRecorder()
			h.ServeHTTP(res, httptest.NewRequest(http.MethodPost, Path, strings.NewReader(tt.body)))
			if res.Code != 400 {
				t.Fatalf("status = %d, want 400: %s", res.Code, res.Body)
			}
		})
	}
	res := httptest.NewRecorder()
	h.ServeHTTP(res, httptest.NewRequest(http.MethodGet, Path, nil))
	if res.Code != 405 {
		t.Errorf("method status = %d, want 405", res.Code)
	}
}

func TestHandlerUpstreamErrors(t *testing.T) {
	for _, status := range []int{401, 403, 429, 500, 301} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Location", "https://example.invalid/")
				w.WriteHeader(status)
				_, _ = io.WriteString(w, "upstream private body")
			}))
			defer upstream.Close()
			h := NewHandler(templateForTest(t), upstream.URL, "")
			res := httptest.NewRecorder()
			h.ServeHTTP(res, httptest.NewRequest(http.MethodPost, Path, strings.NewReader(sampleRequest)))
			want := status
			if status == 500 || status == 301 {
				want = 502
			}
			if res.Code != want || strings.Contains(res.Body.String(), "upstream private body") {
				t.Errorf("status = %d, want %d; body = %s", res.Code, want, res.Body)
			}
		})
	}
}
