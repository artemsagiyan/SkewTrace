package api

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"skewtrace/internal/correlate"
	"skewtrace/internal/model"
	"skewtrace/internal/replay"
	"skewtrace/internal/scenario"
	"skewtrace/internal/store"
)

const maxIngestBytes = 1 << 20

type Options struct {
	Store       *store.Store
	AdminToken  string
	IngestToken string
	Config      correlate.Config
	Version     string
	Web         fs.FS
}

type Server struct {
	store       *store.Store
	adminToken  string
	ingestToken string
	cfg         correlate.Config
	version     string
	web         fs.FS
	hub         *Hub
	startedAt   time.Time
	requests    *counter
}

type counter struct {
	ingested atomic.Int64
	rejected atomic.Int64
}

func New(opts Options) (*Server, error) {
	if opts.Store == nil {
		return nil, fmt.Errorf("store is required")
	}
	if opts.Config.Window == 0 {
		opts.Config = correlate.DefaultConfig()
	}
	if err := opts.Config.Validate(); err != nil {
		return nil, err
	}
	srv := &Server{
		store:       opts.Store,
		adminToken:  opts.AdminToken,
		ingestToken: opts.IngestToken,
		cfg:         opts.Config,
		version:     opts.Version,
		web:         opts.Web,
		hub:         newHub(),
		startedAt:   time.Now().UTC(),
		requests:    &counter{},
	}
	return srv, nil
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/health", s.health)
	mux.HandleFunc("GET /api/v1/apps", s.listApps)
	mux.HandleFunc("GET /api/v1/apps/{id}", s.getApp)
	mux.HandleFunc("GET /api/v1/apps/{id}/timeline", s.timeline)
	mux.HandleFunc("GET /api/v1/findings", s.listFindings)
	mux.HandleFunc("GET /api/v1/findings/{id}", s.getFinding)
	mux.HandleFunc("POST /api/v1/findings/{id}/ack", s.ackFinding)
	mux.HandleFunc("GET /api/v1/containers/{id}/metrics", s.containerMetrics)
	mux.HandleFunc("GET /api/v1/nodes/{id}/metrics", s.nodeMetrics)
	mux.HandleFunc("GET /api/v1/scenarios", s.listScenarios)
	mux.HandleFunc("POST /api/v1/ingest/agent", s.ingest)
	mux.HandleFunc("POST /api/v1/scenarios/{id}/replay", s.replay)
	mux.HandleFunc("GET /api/v1/events", s.events)
	mux.HandleFunc("GET /api/v1/meta", s.meta)
	if s.web != nil {
		mux.Handle("GET /", http.FileServer(http.FS(s.web)))
	}
	return s.withCommon(mux)
}

func (s *Server) withCommon(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy",
			"default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'")
		isIngest := r.URL.Path == "/api/v1/ingest/agent"
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !isIngest {
			if !s.adminOK(r) {
				writeError(w, r, http.StatusUnauthorized, "unauthorized", "требуется токен администратора")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) adminOK(r *http.Request) bool {
	if s.adminToken == "" {
		return true
	}
	token := bearer(r)
	if token == "" {
		token = r.Header.Get("X-SkewTrace-Token")
	}
	return subtle.ConstantTimeCompare([]byte(token), []byte(s.adminToken)) == 1
}

func (s *Server) ingestOK(r *http.Request) bool {
	if s.ingestToken == "" {
		return true
	}
	token := bearer(r)
	return subtle.ConstantTimeCompare([]byte(token), []byte(s.ingestToken)) == 1
}

func bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if strings.HasPrefix(h, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
	}
	return ""
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	snap := s.store.Snapshot()
	apps, containers, tasks, phases, findings := s.store.Counts()
	out := map[string]any{
		"status":     "ok",
		"version":    s.version,
		"uptime_s":   int(time.Since(s.startedAt).Seconds()),
		"updated":    snap.Updated,
		"apps":       apps,
		"containers": containers,
		"tasks":      tasks,
		"phases":     phases,
		"findings":   findings,
		"sources":    snap.Sources,
		"ingested":   s.requests.ingested.Load(),
		"rejected":   s.requests.rejected.Load(),
		"time":       time.Now().UTC(),
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) meta(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"version": s.version,
		"config": map[string]any{
			"window_s":            s.cfg.Window.Seconds(),
			"step_s":              s.cfg.Step.Seconds(),
			"min_tasks":           s.cfg.MinTasks,
			"finding_threshold":   s.cfg.FindingThreshold,
			"alert_threshold":     s.cfg.AlertThreshold,
			"clock_skew_limit_ms": s.cfg.ClockSkewLimit.Milliseconds(),
		},
	})
}

func (s *Server) listApps(w http.ResponseWriter, r *http.Request) {
	apps := s.store.ListApps()
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	state := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("state")))
	out := make([]model.App, 0, len(apps))
	for _, a := range apps {
		if state != "" && strings.ToUpper(a.State) != state {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(a.ID+" "+a.Name+" "+a.User+" "+a.Queue), q) {
			continue
		}
		out = append(out, a)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "count": len(out)})
}

func (s *Server) getApp(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	app, ok := s.store.GetApp(id)
	if !ok {
		writeError(w, r, http.StatusNotFound, "not_found", "приложение не найдено")
		return
	}
	phases := s.store.ListPhases(id)
	tasks := s.store.ListTasks(id, "")
	containers := s.store.ListContainers(id)
	findings := s.store.ListFindings(id)
	writeJSON(w, http.StatusOK, map[string]any{
		"app":        app,
		"phases":     phases,
		"tasks":      tasks,
		"containers": containers,
		"findings":   findings,
	})
}

type timelineItem struct {
	Kind      string    `json:"kind"`
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	StartTime time.Time `json:"start_time"`
	EndTime   time.Time `json:"end_time"`
	TaskCount int       `json:"task_count,omitempty"`
	Level     string    `json:"level,omitempty"`
}

func (s *Server) timeline(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := s.store.GetApp(id); !ok {
		writeError(w, r, http.StatusNotFound, "not_found", "приложение не найдено")
		return
	}
	items := []timelineItem{}
	for _, p := range s.store.ListPhases(id) {
		items = append(items, timelineItem{
			Kind: "phase", ID: p.ID, Name: p.Name, StartTime: p.StartTime,
			EndTime: p.FinishTime, TaskCount: len(p.TaskIDs),
		})
	}
	for _, f := range s.store.ListFindings(id) {
		items = append(items, timelineItem{
			Kind: "finding", ID: f.ID, Name: f.Cause, StartTime: f.WindowStart,
			EndTime: f.WindowEnd, Level: f.Level,
		})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].StartTime.Before(items[j].StartTime) })
	writeJSON(w, http.StatusOK, map[string]any{"app_id": id, "items": items})
}

func (s *Server) listFindings(w http.ResponseWriter, r *http.Request) {
	appID := r.URL.Query().Get("app_id")
	level := strings.ToLower(r.URL.Query().Get("level"))
	status := strings.ToLower(r.URL.Query().Get("status"))
	findings := s.store.ListFindings(appID)
	out := make([]model.Finding, 0, len(findings))
	for _, f := range findings {
		if level != "" && strings.ToLower(f.Level) != level {
			continue
		}
		if status != "" && strings.ToLower(f.Status) != status {
			continue
		}
		out = append(out, f)
	}
	limit := queryInt(r, "limit", 200, 1, 1000)
	total := len(out)
	if len(out) > limit {
		out = out[:limit]
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "count": len(out), "total": total})
}

func (s *Server) getFinding(w http.ResponseWriter, r *http.Request) {
	f, ok := s.store.GetFinding(r.PathValue("id"))
	if !ok {
		writeError(w, r, http.StatusNotFound, "not_found", "находка не найдена")
		return
	}
	phase := model.Phase{}
	for _, p := range s.store.ListPhases(f.AppID) {
		if p.ID == f.PhaseID {
			phase = p
			break
		}
	}
	samples := []model.Sample{}
	if f.SuspectContainerID != "" {
		samples = s.store.AllSamples(f.SuspectContainerID, f.WindowStart.Add(-s.cfg.Window), f.WindowEnd.Add(s.cfg.Window))
	}
	writeJSON(w, http.StatusOK, map[string]any{"finding": f, "phase": phase, "samples": samples})
}

func (s *Server) ackFinding(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Status string `json:"status"`
		Note   string `json:"note"`
	}
	if err := decodeLimited(r, &body, 8<<10); err != nil {
		writeError(w, r, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	status := strings.ToLower(strings.TrimSpace(body.Status))
	if status != "acknowledged" && status != "rejected" && status != "new" {
		writeError(w, r, http.StatusBadRequest, "bad_status", "status должен быть acknowledged, rejected или new")
		return
	}
	if !s.store.SetFindingStatus(id, status) {
		writeError(w, r, http.StatusNotFound, "not_found", "находка не найдена")
		return
	}
	f, _ := s.store.GetFinding(id)
	if err := s.store.Save(); err != nil {
		log.Printf("save after ack: %v", err)
	}
	s.hub.publish(Event{Type: "finding", Time: time.Now().UTC().Format(time.RFC3339), Data: f})
	writeJSON(w, http.StatusOK, f)
}

func (s *Server) containerMetrics(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	from, to := timeRange(r)
	samples := s.store.AllSamples(id, from, to)
	writeJSON(w, http.StatusOK, map[string]any{
		"container_id": id,
		"samples":      samples,
		"count":        len(samples),
	})
}

func (s *Server) nodeMetrics(w http.ResponseWriter, r *http.Request) {
	id := model.NormalizeNode(r.PathValue("id"))
	from, to := timeRange(r)
	all := s.store.Samples("node:" + id)
	out := make([]model.Sample, 0, len(all))
	for _, sm := range all {
		if !from.IsZero() && sm.Time.Before(from) {
			continue
		}
		if !to.IsZero() && sm.Time.After(to) {
			continue
		}
		out = append(out, sm)
	}
	writeJSON(w, http.StatusOK, map[string]any{"node_id": id, "samples": out, "count": len(out)})
}

func (s *Server) listScenarios(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"items": scenario.List()})
}

func (s *Server) ingest(w http.ResponseWriter, r *http.Request) {
	if !s.ingestOK(r) {
		s.requests.rejected.Add(1)
		writeError(w, r, http.StatusUnauthorized, "unauthorized", "неверный токен приема")
		return
	}
	var batch struct {
		NodeID  string         `json:"node_id"`
		Samples []model.Sample `json:"samples"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxIngestBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&batch); err != nil {
		s.requests.rejected.Add(1)
		writeError(w, r, http.StatusBadRequest, "bad_batch", "не удалось прочитать батч: "+err.Error())
		return
	}
	if batch.NodeID == "" {
		s.requests.rejected.Add(1)
		writeError(w, r, http.StatusBadRequest, "bad_batch", "node_id обязателен")
		return
	}
	if len(batch.Samples) == 0 {
		writeJSON(w, http.StatusAccepted, map[string]any{"accepted": 0})
		return
	}
	if len(batch.Samples) > 5000 {
		s.requests.rejected.Add(1)
		writeError(w, r, http.StatusRequestEntityTooLarge, "too_many_samples", "не более 5000 точек за батч")
		return
	}
	now := time.Now().UTC()
	clean := make([]model.Sample, 0, len(batch.Samples))
	for _, sm := range batch.Samples {
		if sm.ContainerID == "" && sm.NodeID == "" {
			continue
		}
		if sm.NodeID == "" {
			sm.NodeID = batch.NodeID
		}
		if sm.Time.IsZero() || sm.Time.After(now.Add(5*time.Minute)) {
			continue
		}
		if sm.Source == "" {
			sm.Source = "agent"
		}
		clean = append(clean, sm)
	}
	accepted := s.store.MergeSamples(batch.NodeID, clean)
	s.store.SetSource("agent:"+batch.NodeID, strconv.FormatInt(now.Unix(), 10), nil)
	if err := s.store.Save(); err != nil {
		log.Printf("save after ingest: %v", err)
	}
	s.requests.ingested.Add(int64(accepted))
	s.hub.publish(Event{Type: "samples", Time: now.Format(time.RFC3339), Data: map[string]any{
		"node_id": batch.NodeID, "accepted": accepted,
	}})
	writeJSON(w, http.StatusAccepted, map[string]any{"accepted": accepted})
}

func (s *Server) replay(w http.ResponseWriter, r *http.Request) {
	id := strings.ToUpper(r.PathValue("id"))
	def, ok := scenario.Find(id)
	if !ok {
		writeError(w, r, http.StatusNotFound, "not_found", "сценарий не найден")
		return
	}
	result, err := replay.Run(def, s.cfg)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "replay_failed", err.Error())
		return
	}
	if r.URL.Query().Get("store") == "1" || r.URL.Query().Get("store") == "true" {
		bundle, err := replay.Generate(def)
		if err == nil {
			replay.FillStore(s.store, bundle, result.Findings)
			_ = s.store.Save()
		}
	}
	s.hub.publish(Event{Type: "replay", Time: time.Now().UTC().Format(time.RFC3339), Data: result})
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, r, http.StatusInternalServerError, "no_stream", "поток событий недоступен")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	ch := s.hub.subscribe()
	defer s.hub.unsubscribe(ch)
	ready, _ := json.Marshal(Event{Type: "ready", Time: time.Now().UTC().Format(time.RFC3339)})
	fmt.Fprintf(w, "event: ready\ndata: %s\n\n", ready)
	flusher.Flush()
	keepalive := time.NewTicker(20 * time.Second)
	defer keepalive.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case frame, ok := <-ch:
			if !ok {
				return
			}
			if _, err := w.Write(frame); err != nil {
				return
			}
			flusher.Flush()
		case <-keepalive.C:
			if _, err := io.WriteString(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

type errorBody struct {
	Error     string `json:"error"`
	Code      string `json:"code"`
	RequestID string `json:"request_id,omitempty"`
}

func writeError(w http.ResponseWriter, r *http.Request, status int, code, msg string) {
	writeJSON(w, status, errorBody{Error: msg, Code: code, RequestID: requestID(r)})
}

func requestID(r *http.Request) string {
	if id := r.Header.Get("X-Request-Id"); id != "" {
		return id
	}
	return fmt.Sprintf("%x", time.Now().UnixNano())
}

func decodeLimited(r *http.Request, v any, limit int64) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		return err
	}
	if int64(len(body)) > limit {
		return fmt.Errorf("тело запроса больше %d байт", limit)
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return fmt.Errorf("тело запроса пустое")
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	return nil
}

func queryInt(r *http.Request, key string, fallback, minV, maxV int) int {
	v := r.URL.Query().Get(key)
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	if n < minV {
		return minV
	}
	if n > maxV {
		return maxV
	}
	return n
}

func timeRange(r *http.Request) (time.Time, time.Time) {
	var from, to time.Time
	if v := r.URL.Query().Get("from"); v != "" {
		from, _ = time.Parse(time.RFC3339, v)
	}
	if v := r.URL.Query().Get("to"); v != "" {
		to, _ = time.Parse(time.RFC3339, v)
	}
	return from, to
}
