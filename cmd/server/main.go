package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"skewtrace/internal/analysis"
	"skewtrace/internal/api"
	"skewtrace/internal/config"
	"skewtrace/internal/replay"
	"skewtrace/internal/scenario"
	"skewtrace/internal/store"
	"skewtrace/web"
)

var version = "0.9.0"

func main() {
	listen := flag.String("listen", "", "адрес прослушивания, переопределяет SKEWTRACE_LISTEN")
	data := flag.String("data", "", "файл хранилища, переопределяет SKEWTRACE_DATA")
	demo := flag.Bool("demo", false, "загрузить сценарий S3 при пустом хранилище")
	once := flag.Bool("analyze-once", false, "выполнить анализ, записать результат и выйти")
	flag.Parse()

	log.SetFlags(log.LstdFlags | log.LUTC)
	cfg := config.Default()
	if *listen != "" {
		cfg.Listen = *listen
	}
	if *data != "" {
		cfg.DataFile = *data
	}
	cfg.AdminToken = tokenFromFile(os.Getenv("SKEWTRACE_ADMIN_TOKEN_FILE"), cfg.AdminToken)
	cfg.IngestToken = tokenFromFile(os.Getenv("SKEWTRACE_INGEST_TOKEN_FILE"), cfg.IngestToken)
	if cfg.AdminToken == "" {
		log.Println("внимание: токен администратора не задан, изменения через API открыты")
	}
	if cfg.IngestToken == "" {
		log.Println("внимание: токен приема не задан, агент может писать без проверки")
	}
	if err := cfg.Validate(); err != nil {
		log.Fatal(err)
	}

	st, err := store.New(cfg.DataFile)
	if err != nil {
		log.Fatal(err)
	}
	if *demo {
		if apps := st.ListApps(); len(apps) == 0 {
			if err := loadDemo(st, cfg); err != nil {
				log.Fatal(err)
			}
		}
	}
	runAnalysis := func() {
		findings := analysis.Run(st.Snapshot(), cfg.Correlation)
		if len(findings) == 0 {
			return
		}
		for _, f := range findings {
			st.ReplacePhaseFinding(f)
		}
		st.SetSource("correlator", time.Now().UTC().Format(time.RFC3339), nil)
		if err := st.Save(); err != nil {
			log.Printf("ошибка сохранения: %v", err)
		}
	}
	runAnalysis()
	if *once {
		_, _, _, _, n := st.Counts()
		log.Printf("анализ завершен, находок: %d", n)
		return
	}

	srv, err := api.New(api.Options{
		Store:       st,
		AdminToken:  cfg.AdminToken,
		IngestToken: cfg.IngestToken,
		Config:      cfg.Correlation,
		Version:     version,
		Web:         web.FS,
	})
	if err != nil {
		log.Fatal(err)
	}
	httpSrv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       90 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		ticker := time.NewTicker(cfg.AnalysisInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				runAnalysis()
			}
		}
	}()
	go func() {
		log.Printf("SkewTrace %s слушает %s, данные %s", version, cfg.Listen, cfg.DataFile)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("HTTP сервер остановлен: %v", err)
			stop()
		}
	}()
	<-ctx.Done()
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(shutdown); err != nil {
		log.Printf("остановка: %v", err)
	}
	if err := st.Save(); err != nil {
		log.Printf("сохранение при остановке: %v", err)
	}
	log.Println("остановлено")
}

func loadDemo(st *store.Store, cfg config.Config) error {
	def, ok := scenario.Find("S3")
	if !ok {
		return errors.New("сценарий S3 не найден")
	}
	bundle, err := replay.Generate(def)
	if err != nil {
		return err
	}
	replay.FillStore(st, bundle, analysis.Run(bundle.Data, cfg.Correlation))
	return st.Save()
}

func tokenFromFile(path, fallback string) string {
	if strings.TrimSpace(path) == "" {
		return fallback
	}
	b, err := os.ReadFile(path)
	if err != nil {
		log.Printf("не удалось прочитать файл токена %s: %v", path, err)
		return fallback
	}
	return strings.TrimSpace(string(b))
}
