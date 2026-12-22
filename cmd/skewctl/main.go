package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"skewtrace/internal/correlate"
	"skewtrace/internal/model"
	"skewtrace/internal/replay"
	"skewtrace/internal/scenario"
	"skewtrace/internal/store"
)

const version = "0.9.0"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "ошибка:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		usage()
		return nil
	}
	switch args[0] {
	case "scenarios":
		return cmdScenarios(args[1:])
	case "replay":
		return cmdReplay(args[1:])
	case "find", "findings":
		return cmdFind(args[1:])
	case "inspect":
		return cmdInspect(args[1:])
	case "apps":
		return cmdApps(args[1:])
	case "export":
		return cmdExport(args[1:])
	case "health":
		return cmdHealth(args[1:])
	case "verify":
		return cmdVerify(args[1:])
	case "version", "--version", "-v":
		fmt.Println("skewctl", version)
		return nil
	case "help", "--help", "-h":
		usage()
		return nil
	default:
		return fmt.Errorf("неизвестная команда %q, см. skewctl help", args[0])
	}
}

func usage() {
	fmt.Print(`skewctl: проверка и разбор данных SkewTrace

  skewctl scenarios
  skewctl replay --scenario S3 [--json] [--save data/skewtrace.json]
  skewctl replay --all [--json]
  skewctl apps [--data data/skewtrace.json] [--api http://localhost:8080]
  skewctl find [--data ... | --api ...] [--level high] [--app ID]
  skewctl inspect <finding_id> [--data ... | --api ...]
  skewctl export --format json|csv [--out file] [--data ... | --api ...]
  skewctl health [--api http://localhost:8080]
  skewctl verify [--data ...]

Токен администратора читается из SKEWTRACE_ADMIN_TOKEN или --token.
`)
}

type source struct {
	local *store.Store
	base  string
	token string
	http  *http.Client
}

func openSource(dataPath, apiURL, token string) (*source, error) {
	apiURL = strings.TrimRight(strings.TrimSpace(apiURL), "/")
	if apiURL != "" {
		return &source{base: apiURL, token: token, http: &http.Client{Timeout: 10 * time.Second}}, nil
	}
	if dataPath == "" {
		dataPath = "data/skewtrace.json"
	}
	s, err := store.New(dataPath)
	if err != nil {
		return nil, err
	}
	return &source{local: s}, nil
}

func (s *source) get(path string, out any) error {
	if s.local != nil {
		switch path {
		case "/api/v1/apps":
			*out.(*appsResponse) = appsResponse{Items: s.local.ListApps()}
			return nil
		case "/api/v1/findings":
			*out.(*findingsResponse) = findingsResponse{Items: s.local.ListFindings("")}
			return nil
		}
		if strings.HasPrefix(path, "/api/v1/apps/") {
			id := strings.TrimPrefix(path, "/api/v1/apps/")
			if id == "" || strings.Contains(id, "/") {
				return fmt.Errorf("локальный источник не поддерживает %s", path)
			}
			app, ok := s.local.GetApp(id)
			if !ok {
				return errNotFound
			}
			*out.(*appDetail) = appDetail{
				App:        app,
				Phases:     s.local.ListPhases(id),
				Tasks:      s.local.ListTasks(id, ""),
				Containers: s.local.ListContainers(id),
				Findings:   s.local.ListFindings(id),
			}
			return nil
		}
		if strings.HasPrefix(path, "/api/v1/findings/") {
			id := strings.TrimPrefix(path, "/api/v1/findings/")
			f, ok := s.local.GetFinding(id)
			if !ok {
				return errNotFound
			}
			*out.(*findingDetail) = findingDetail{
				Finding: f,
				Samples: s.local.AllSamples(f.SuspectContainerID, time.Time{}, time.Time{}),
			}
			return nil
		}
		return fmt.Errorf("локальный источник не поддерживает %s", path)
	}
	req, err := http.NewRequest(http.MethodGet, s.base+path, nil)
	if err != nil {
		return err
	}
	s.auth(req)
	resp, err := s.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return errNotFound
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("API вернул %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func (s *source) post(path string, body any, out any) error {
	if s.local != nil {
		return fmt.Errorf("изменение через локальный файл не поддерживается, используйте API")
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, s.base+path, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	s.auth(req)
	resp, err := s.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("API вернул %s: %s", resp.Status, strings.TrimSpace(string(data)))
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func (s *source) auth(req *http.Request) {
	if s.token != "" {
		req.Header.Set("Authorization", "Bearer "+s.token)
	}
}

var errNotFound = errors.New("не найдено")

type appsResponse struct {
	Items []model.App `json:"items"`
	Count int         `json:"count"`
}

type findingsResponse struct {
	Items []model.Finding `json:"items"`
	Count int             `json:"count"`
	Total int             `json:"total"`
}

type findingDetail struct {
	Finding model.Finding  `json:"finding"`
	Phase   model.Phase    `json:"phase"`
	Samples []model.Sample `json:"samples"`
}

type appDetail struct {
	App        model.App         `json:"app"`
	Phases     []model.Phase     `json:"phases"`
	Tasks      []model.Task      `json:"tasks"`
	Containers []model.Container `json:"containers"`
	Findings   []model.Finding   `json:"findings"`
}

func cmdScenarios(args []string) error {
	fs := flag.NewFlagSet("scenarios", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "вывод в JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	defs := scenario.List()
	if *asJSON {
		return printJSON(defs)
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tСЦЕНАРИЙ\tПЕРЕКОС\tОЖИДАЕМАЯ ПРИЧИНА")
	for _, d := range defs {
		skew := "нет"
		if d.ExpectedFinding {
			skew = "есть"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", d.ID, d.Name, skew, d.ExpectedCause)
	}
	return w.Flush()
}

func levelLabel(level string) string {
	switch level {
	case "high":
		return "высокий"
	case "medium":
		return "средний"
	case "low":
		return "слабый"
	case "info":
		return "наблюдение"
	default:
		return level
	}
}

func cmdReplay(args []string) error {
	fs := flag.NewFlagSet("replay", flag.ContinueOnError)
	id := fs.String("scenario", "", "идентификатор сценария, например S3")
	all := fs.Bool("all", false, "прогнать все сценарии")
	asJSON := fs.Bool("json", false, "вывод в JSON")
	save := fs.String("save", "", "записать результат в JSON-хранилище")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if !*all && *id == "" {
		return fmt.Errorf("укажите --scenario S3 или --all")
	}
	defs := scenario.List()
	if *id != "" {
		def, ok := scenario.Find(strings.ToUpper(*id))
		if !ok {
			return fmt.Errorf("сценарий %s не найден", *id)
		}
		defs = []scenario.Definition{def}
	}
	results := make([]replay.Result, 0, len(defs))
	failed := 0
	for _, def := range defs {
		res, err := replay.Run(def, correlate.DefaultConfig())
		if err != nil {
			return err
		}
		results = append(results, res)
		if !res.Correct {
			failed++
		}
	}
	if !*asJSON {
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tИТОГ\tНАХОДОК\tУРОВЕНЬ\tПРИЧИНА\tОЦЕНКА\tПРИМЕЧАНИЕ")
		for _, r := range results {
			verdict := "совпало"
			if !r.Correct {
				verdict = "расхождение"
			}
			findings := "-"
			level := "-"
			cause := "-"
			score := "-"
			if len(r.Findings) > 0 {
				findings = strconv.Itoa(len(r.Findings))
				level = levelLabel(r.Findings[0].Level)
				cause = r.Findings[0].Cause
				score = fmt.Sprintf("%.3f", r.Findings[0].CombinedScore)
			}
			note := ""
			if r.SourceDelayMS > 0 {
				note = fmt.Sprintf("источник задержан на %d мс", r.SourceDelayMS)
			}
			if r.Scenario.ID == "S12" && len(r.Findings) > 0 && r.Findings[0].Quality.ClockSkewMS != 0 {
				note = fmt.Sprintf("часы расходятся на %d мс", r.Findings[0].Quality.ClockSkewMS)
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", r.Scenario.ID, verdict, findings, level, cause, score, note)
		}
		if err := w.Flush(); err != nil {
			return err
		}
	} else {
		if err := printJSON(results); err != nil {
			return err
		}
	}
	if *save != "" {
		target, err := store.New(*save)
		if err != nil {
			return err
		}
		for i, def := range defs {
			bundle, err := replay.Generate(def)
			if err != nil {
				return err
			}
			replay.FillStore(target, bundle, results[i].Findings)
		}
		if err := target.Save(); err != nil {
			return err
		}
		if !*asJSON {
			fmt.Fprintf(os.Stderr, "результат сохранен в %s\n", *save)
		}
	}
	if failed > 0 {
		return fmt.Errorf("сценариев с расхождением: %d", failed)
	}
	return nil
}

func cmdApps(args []string) error {
	fs := flag.NewFlagSet("apps", flag.ContinueOnError)
	data := fs.String("data", "", "путь к JSON-хранилищу")
	api := fs.String("api", os.Getenv("SKEWTRACE_API"), "адрес API")
	token := fs.String("token", os.Getenv("SKEWTRACE_ADMIN_TOKEN"), "токен администратора")
	asJSON := fs.Bool("json", false, "вывод в JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	src, err := openSource(*data, *api, *token)
	if err != nil {
		return err
	}
	var resp appsResponse
	if err := src.get("/api/v1/apps", &resp); err != nil {
		return err
	}
	if *asJSON {
		return printJSON(resp)
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tИМЯ\tСОСТОЯНИЕ\tНАЧАЛО\tУЗЛЫ")
	for _, a := range resp.Items {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", a.ID, a.Name, a.State,
			a.StartTime.Format("2006-01-02 15:04"), strings.Join(a.Nodes, ","))
	}
	return w.Flush()
}

func cmdFind(args []string) error {
	fs := flag.NewFlagSet("find", flag.ContinueOnError)
	data := fs.String("data", "", "путь к JSON-хранилищу")
	api := fs.String("api", os.Getenv("SKEWTRACE_API"), "адрес API")
	token := fs.String("token", os.Getenv("SKEWTRACE_ADMIN_TOKEN"), "токен администратора")
	app := fs.String("app", "", "фильтр по приложению")
	level := fs.String("level", "", "фильтр по уровню")
	status := fs.String("status", "", "фильтр по статусу")
	asJSON := fs.Bool("json", false, "вывод в JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	src, err := openSource(*data, *api, *token)
	if err != nil {
		return err
	}
	var resp findingsResponse
	if err := src.get("/api/v1/findings", &resp); err != nil {
		return err
	}
	filtered := make([]model.Finding, 0, len(resp.Items))
	for _, f := range resp.Items {
		if *app != "" && f.AppID != *app {
			continue
		}
		if *level != "" && !strings.EqualFold(f.Level, *level) {
			continue
		}
		if *status != "" && !strings.EqualFold(f.Status, *status) {
			continue
		}
		filtered = append(filtered, f)
	}
	if *asJSON {
		return printJSON(findingsResponse{Items: filtered, Count: len(filtered), Total: resp.Total})
	}
	if len(filtered) == 0 {
		fmt.Println("находок нет")
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tУРОВЕНЬ\tОЦЕНКА\tТИП\tПРИЧИНА\tУЗЕЛ\tСТАТУС")
	for _, f := range filtered {
		fmt.Fprintf(w, "%s\t%s\t%.3f\t%s\t%s\t%s\t%s\n", f.ID, f.Level,
			f.CombinedScore, f.Type, f.Cause, f.SuspectNodeID, f.Status)
	}
	return w.Flush()
}

func cmdInspect(args []string) error {
	fs := flag.NewFlagSet("inspect", flag.ContinueOnError)
	data := fs.String("data", "", "путь к JSON-хранилищу")
	api := fs.String("api", os.Getenv("SKEWTRACE_API"), "адрес API")
	token := fs.String("token", os.Getenv("SKEWTRACE_ADMIN_TOKEN"), "токен администратора")
	asJSON := fs.Bool("json", false, "вывод в JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("нужен идентификатор находки")
	}
	id := fs.Arg(0)
	src, err := openSource(*data, *api, *token)
	if err != nil {
		return err
	}
	var detail findingDetail
	if err := src.get("/api/v1/findings/"+id, &detail); err != nil {
		return err
	}
	if *asJSON {
		return printJSON(detail)
	}
	f := detail.Finding
	fmt.Printf("Находка %s\n", f.ID)
	fmt.Printf("Приложение: %s\nФаза: %s\n", f.AppID, f.PhaseID)
	fmt.Printf("Окно: %s .. %s\n", f.WindowStart.Format(time.RFC3339), f.WindowEnd.Format(time.RFC3339))
	fmt.Printf("Тип: %s, причина: %s (уверенность %.2f)\n", f.Type, f.Cause, f.CauseConfidence)
	fmt.Printf("Уровень: %s, оценка: L %.3f, P %.3f, C %.3f\n", f.Level,
		f.LogicalScore, f.PhysicalScore, f.CombinedScore)
	fmt.Printf("Коэффициент перекоса: %.3f\n", f.SkewCoefficient)
	fmt.Printf("Подозрительная задача: %s\nКонтейнер: %s\nУзел: %s\n",
		orDash(f.SuspectTaskID), orDash(f.SuspectContainerID), orDash(f.SuspectNodeID))
	fmt.Printf("Привязка: %s (%.2f)\n", orDash(f.MappingPath), f.MappingConfidence)
	fmt.Printf("Статус: %s\n\n", f.Status)
	fmt.Println("Доказательства:")
	for _, e := range f.Evidence {
		fmt.Printf("  - %s\n", e.Text)
	}
	fmt.Println("\nРекомендации:")
	for _, r := range f.Recommendation {
		fmt.Printf("  - %s\n", r)
	}
	q := f.Quality
	missing := strings.Join(q.MissingGroups, ",")
	if missing == "" {
		missing = "-"
	}
	fmt.Printf("\nКачество: покрытие %.2f, задач %.2f, пропуски %s, часы %d мс\n",
		q.SampleCoverage, q.ReportedTaskRatio, missing, q.ClockSkewMS)
	return nil
}

func cmdExport(args []string) error {
	fs := flag.NewFlagSet("export", flag.ContinueOnError)
	data := fs.String("data", "", "путь к JSON-хранилищу")
	api := fs.String("api", os.Getenv("SKEWTRACE_API"), "адрес API")
	token := fs.String("token", os.Getenv("SKEWTRACE_ADMIN_TOKEN"), "токен администратора")
	format := fs.String("format", "json", "json или csv")
	out := fs.String("out", "", "файл результата, по умолчанию stdout")
	if err := fs.Parse(args); err != nil {
		return err
	}
	src, err := openSource(*data, *api, *token)
	if err != nil {
		return err
	}
	var resp findingsResponse
	if err := src.get("/api/v1/findings", &resp); err != nil {
		return err
	}
	var buf bytes.Buffer
	switch strings.ToLower(*format) {
	case "json":
		enc := json.NewEncoder(&buf)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		if err := enc.Encode(resp.Items); err != nil {
			return err
		}
	case "csv":
		w := csv.NewWriter(&buf)
		header := []string{"id", "app_id", "phase_id", "level", "type", "cause",
			"combined_score", "logical_score", "physical_score", "skew_coefficient",
			"suspect_task_id", "suspect_container_id", "suspect_node_id",
			"window_start", "window_end", "status", "recommendation"}
		if err := w.Write(header); err != nil {
			return err
		}
		for _, f := range resp.Items {
			row := []string{
				f.ID, f.AppID, f.PhaseID, f.Level, f.Type, f.Cause,
				fmt.Sprintf("%.3f", f.CombinedScore), fmt.Sprintf("%.3f", f.LogicalScore),
				fmt.Sprintf("%.3f", f.PhysicalScore), fmt.Sprintf("%.3f", f.SkewCoefficient),
				f.SuspectTaskID, f.SuspectContainerID, f.SuspectNodeID,
				f.WindowStart.Format(time.RFC3339), f.WindowEnd.Format(time.RFC3339),
				f.Status, strings.Join(f.Recommendation, " | "),
			}
			if err := w.Write(row); err != nil {
				return err
			}
		}
		w.Flush()
		if err := w.Error(); err != nil {
			return err
		}
	default:
		return fmt.Errorf("формат %q не поддерживается", *format)
	}
	if *out == "" {
		_, err := os.Stdout.Write(buf.Bytes())
		return err
	}
	return os.WriteFile(*out, buf.Bytes(), 0o644)
}

func cmdHealth(args []string) error {
	fs := flag.NewFlagSet("health", flag.ContinueOnError)
	api := fs.String("api", envDefault("SKEWTRACE_API", "http://localhost:8080"), "адрес API")
	token := fs.String("token", os.Getenv("SKEWTRACE_ADMIN_TOKEN"), "токен администратора")
	asJSON := fs.Bool("json", false, "вывод в JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	src, err := openSource("", *api, *token)
	if err != nil {
		return err
	}
	var body map[string]any
	if err := src.get("/api/v1/health", &body); err != nil {
		return err
	}
	if *asJSON {
		return printJSON(body)
	}
	keys := make([]string, 0, len(body))
	for k := range body {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	for _, k := range keys {
		fmt.Fprintf(w, "%s\t%v\n", k, body[k])
	}
	return w.Flush()
}

func cmdVerify(args []string) error {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	data := fs.String("data", "", "путь к JSON-хранилищу")
	api := fs.String("api", os.Getenv("SKEWTRACE_API"), "адрес API")
	token := fs.String("token", os.Getenv("SKEWTRACE_ADMIN_TOKEN"), "токен администратора")
	if err := fs.Parse(args); err != nil {
		return err
	}
	problems := []string{}
	cfg := correlate.DefaultConfig()
	if err := cfg.Validate(); err != nil {
		problems = append(problems, "конфигурация коррелятора: "+err.Error())
	}
	if *api == "" {
		path := *data
		if path == "" {
			path = envDefault("SKEWTRACE_DATA", "data/skewtrace.json")
		}
		st, err := store.New(path)
		if err != nil {
			problems = append(problems, "хранилище: "+err.Error())
		} else {
			apps, containers, tasks, phases, findings := st.Counts()
			fmt.Printf("Хранилище %s: приложений %d, контейнеров %d, задач %d, фаз %d, находок %d\n",
				path, apps, containers, tasks, phases, findings)
			if apps == 0 {
				problems = append(problems, "в хранилище нет приложений")
			}
			issues := validateData(st.Snapshot())
			problems = append(problems, issues...)
		}
	} else {
		src, err := openSource("", *api, *token)
		if err != nil {
			return err
		}
		var health map[string]any
		if err := src.get("/api/v1/health", &health); err != nil {
			problems = append(problems, "API: "+err.Error())
		} else {
			fmt.Printf("API %s отвечает, статус %v\n", *api, health["status"])
		}
	}
	for _, def := range scenario.List() {
		res, err := replay.Run(def, cfg)
		if err != nil {
			problems = append(problems, def.ID+": "+err.Error())
			continue
		}
		if !res.Correct {
			problems = append(problems, def.ID+": эталонный результат не совпал")
		}
	}
	if len(problems) == 0 {
		fmt.Println("проверка пройдена")
		return nil
	}
	for _, p := range problems {
		fmt.Fprintln(os.Stderr, "проблема:", p)
	}
	return fmt.Errorf("проблем: %d", len(problems))
}

func validateData(data store.Data) []string {
	out := []string{}
	for id, c := range data.Containers {
		if c.AppID == "" {
			out = append(out, "контейнер "+id+" без app_id")
		}
		if c.NodeID == "" {
			out = append(out, "контейнер "+id+" без узла")
		}
		if _, ok := data.Apps[c.AppID]; !ok {
			out = append(out, "контейнер "+id+" ссылается на неизвестное приложение")
		}
	}
	for id, t := range data.Tasks {
		if _, ok := data.Phases[t.PhaseID]; !ok {
			out = append(out, "задача "+id+" ссылается на неизвестную фазу")
		}
	}
	for _, f := range data.Findings {
		if f.Level == "" || f.Cause == "" {
			out = append(out, "находка "+f.ID+" неполная")
		}
	}
	return out
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func envDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
