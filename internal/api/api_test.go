package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"skewtrace/internal/analysis"
	"skewtrace/internal/correlate"
	"skewtrace/internal/replay"
	"skewtrace/internal/scenario"
	"skewtrace/internal/store"
)

func testServer(t *testing.T) (*Server, *store.Store) {
	t.Helper()
	st, err := store.New("")
	if err != nil {
		t.Fatal(err)
	}
	def, _ := scenario.Find("S3")
	bundle, err := replay.Generate(def)
	if err != nil {
		t.Fatal(err)
	}
	findings := analysis.Run(bundle.Data, correlate.DefaultConfig())
	replay.FillStore(st, bundle, findings)
	srv, err := New(Options{
		Store:       st,
		AdminToken:  "admin",
		IngestToken: "ingest",
		Config:      correlate.DefaultConfig(),
		Version:     "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	return srv, st
}

func do(t *testing.T, h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHealthAndApps(t *testing.T) {
	srv, _ := testServer(t)
	h := srv.Handler()

	rec := do(t, h, httptest.NewRequest(http.MethodGet, "/api/v1/health", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("health %d: %s", rec.Code, rec.Body.String())
	}
	var health map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &health); err != nil {
		t.Fatal(err)
	}
	if health["status"] != "ok" {
		t.Fatalf("unexpected health: %v", health)
	}

	rec = do(t, h, httptest.NewRequest(http.MethodGet, "/api/v1/apps", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("apps %d: %s", rec.Code, rec.Body.String())
	}
	var apps struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &apps); err != nil {
		t.Fatal(err)
	}
	if len(apps.Items) != 1 {
		t.Fatalf("apps=%d, want 1", len(apps.Items))
	}

	rec = do(t, h, httptest.NewRequest(http.MethodGet, "/api/v1/apps/"+apps.Items[0].ID, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("app %d: %s", rec.Code, rec.Body.String())
	}
}

func TestIngestValidationAndAuth(t *testing.T) {
	srv, st := testServer(t)
	h := srv.Handler()
	body := `{"node_id":"worker-1","samples":[{"time":"2026-01-15T10:00:00Z","container_id":"c1","cpu_usage_ns":10}]}`

	req := httptest.NewRequest(http.MethodPost, "/api/v1/ingest/agent", strings.NewReader(body))
	rec := do(t, h, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("ingest without token: %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/v1/ingest/agent", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer ingest")
	rec = do(t, h, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("ingest %d: %s", rec.Code, rec.Body.String())
	}
	if got := len(st.Samples("c1")); got != 1 {
		t.Fatalf("samples=%d, want 1", got)
	}

	// A redelivered buffer must not double the series.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/ingest/agent", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer ingest")
	rec = do(t, h, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("repeat ingest %d: %s", rec.Code, rec.Body.String())
	}
	if got := len(st.Samples("c1")); got != 1 {
		t.Fatalf("duplicate samples: %d", got)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/v1/ingest/agent", bytes.NewReader([]byte(`{"node_id":`)))
	req.Header.Set("Authorization", "Bearer ingest")
	rec = do(t, h, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed batch: %d", rec.Code)
	}
}

func TestFindingAck(t *testing.T) {
	srv, st := testServer(t)
	h := srv.Handler()
	findings := st.ListFindings("")
	if len(findings) == 0 {
		t.Fatal("fixture has no findings")
	}
	id := findings[0].ID

	req := httptest.NewRequest(http.MethodPost, "/api/v1/findings/"+id+"/ack",
		strings.NewReader(`{"status":"acknowledged"}`))
	rec := do(t, h, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("ack without token: %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/v1/findings/"+id+"/ack",
		strings.NewReader(`{"status":"acknowledged"}`))
	req.Header.Set("Authorization", "Bearer admin")
	rec = do(t, h, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("ack %d: %s", rec.Code, rec.Body.String())
	}
	got, _ := st.GetFinding(id)
	if got.Status != "acknowledged" {
		t.Fatalf("status=%q", got.Status)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/v1/findings/"+id+"/ack",
		strings.NewReader(`{"status":"bogus"}`))
	req.Header.Set("Authorization", "Bearer admin")
	rec = do(t, h, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad status: %d", rec.Code)
	}
}

func TestFindingDetailAndMetrics(t *testing.T) {
	srv, st := testServer(t)
	h := srv.Handler()
	f := st.ListFindings("")[0]
	rec := do(t, h, httptest.NewRequest(http.MethodGet, "/api/v1/findings/"+f.ID, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("detail %d: %s", rec.Code, rec.Body.String())
	}
	var detail struct {
		Finding struct {
			ID       string `json:"id"`
			Evidence []any  `json:"evidence"`
		} `json:"finding"`
		Samples []any `json:"samples"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Finding.ID != f.ID || len(detail.Finding.Evidence) == 0 {
		t.Fatalf("incomplete detail: %+v", detail.Finding)
	}
	if len(detail.Samples) == 0 {
		t.Fatal("no samples in finding detail")
	}

	rec = do(t, h, httptest.NewRequest(http.MethodGet, "/api/v1/containers/"+f.SuspectContainerID+"/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("container metrics %d", rec.Code)
	}
	rec = do(t, h, httptest.NewRequest(http.MethodGet, "/api/v1/nodes/worker-2/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("node metrics %d", rec.Code)
	}
}

func TestReplayRoute(t *testing.T) {
	srv, _ := testServer(t)
	h := srv.Handler()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/scenarios/S1/replay", nil)
	req.Header.Set("Authorization", "Bearer admin")
	rec := do(t, h, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("replay %d: %s", rec.Code, rec.Body.String())
	}
	var res replay.Result
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if !res.Correct || len(res.Findings) != 0 {
		t.Fatalf("S1 replay: correct=%v findings=%d", res.Correct, len(res.Findings))
	}
}
