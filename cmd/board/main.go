// Command board runs the Scribbles Board server and the quick-capture CLI.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/bcrypt"

	"scribbles/internal/config"
	"scribbles/internal/web"
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "add", "capture":
			if err := cliAdd(os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, "board:", err)
				os.Exit(1)
			}
			return
		case "hash", "hash-password":
			if err := cliHash(os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, "board:", err)
				os.Exit(1)
			}
			return
		case "version", "--version", "-v":
			fmt.Println("scribbles-board " + web.Version)
			return
		case "help", "--help", "-h":
			usage()
			return
		}
	}
	runServer()
}

func usage() {
	fmt.Println(`Scribbles Board - experiment and job board for the Scribbles AI stack

Usage:
  board                      start the server
  board add [--body TEXT] [--project KEY] "task title"
  board hash "my password"     print a bcrypt hash for BOARD_PASSWORD_HASH
  board version

Environment: see .env / README.md (BOARD_ADDR, BOARD_DB_PATH, ...).`)
}

func cliHash(args []string) error {
	pw := ""
	if len(args) > 0 {
		pw = strings.TrimSpace(strings.Join(args, " "))
	}
	if pw == "" {
		return errors.New(`usage: board hash "my password"`)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	fmt.Println(string(hash))
	return nil
}

func runServer() {
	cfg := config.Load()
	srv, err := web.New(cfg)
	if err != nil {
		log.Fatal(err)
	}
	defer srv.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	srv.StartReminders(ctx)
	srv.StartAI(ctx)
	srv.StartNtfySubscriber(ctx)
	srv.StartInfraAlerts(ctx)

	httpSrv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("listen: %v", err)
		}
	}()
	log.Printf("Scribbles Board %s listening on %s (mode=%s, db=%s, storage=%s)", web.Version, cfg.Addr, cfg.Mode, cfg.DBPath, storageLabel(cfg))

	var hookSrv *http.Server
	if cfg.HooksEnabled() {
		hookSrv = &http.Server{
			Addr:              cfg.HookListen,
			Handler:           srv.HookHandler(),
			ReadHeaderTimeout: 5 * time.Second,
		}
		go func() {
			if err := hookSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Fatalf("hook listen: %v", err)
			}
		}()
		log.Printf("Scribbles webhook listener on %s", cfg.HookListen)
	} else if cfg.AI() {
		log.Printf("Scribbles webhook listener disabled (set HOOK_LISTEN and HOOK_SECRET)")
	}

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
	if hookSrv != nil {
		_ = hookSrv.Shutdown(shutdownCtx)
	}
}

func storageLabel(cfg config.Config) string {
	if cfg.UseS3() {
		return "silo-s3"
	}
	return "local"
}

func cliAdd(args []string) error {
	body, project := "", ""
	baseURL := envOr("BOARD_URL", "http://127.0.0.1:8080")
	var titleParts []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--body" || a == "-b":
			i++
			if i < len(args) {
				body = args[i]
			}
		case strings.HasPrefix(a, "--body="):
			body = strings.TrimPrefix(a, "--body=")
		case a == "--project" || a == "-p":
			i++
			if i < len(args) {
				project = args[i]
			}
		case strings.HasPrefix(a, "--project="):
			project = strings.TrimPrefix(a, "--project=")
		case a == "--url":
			i++
			if i < len(args) {
				baseURL = args[i]
			}
		case strings.HasPrefix(a, "--url="):
			baseURL = strings.TrimPrefix(a, "--url=")
		default:
			titleParts = append(titleParts, a)
		}
	}
	title := strings.TrimSpace(strings.Join(titleParts, " "))
	if title == "" {
		return errors.New("a title is required: board add \"fix nginx config\"")
	}
	token := os.Getenv("BOARD_API_TOKEN")
	if token == "" {
		return errors.New("BOARD_API_TOKEN is not set")
	}

	client := &http.Client{Timeout: 15 * time.Second}
	payload := map[string]any{"title": title, "body": body}
	endpoint := strings.TrimRight(baseURL, "/") + "/api/v1/capture"

	if project != "" {
		projects, err := apiGET(client, strings.TrimRight(baseURL, "/")+"/api/v1/projects", token)
		if err != nil {
			return err
		}
		var list struct {
			Projects []struct {
				ID  int64  `json:"id"`
				Key string `json:"key"`
			} `json:"projects"`
		}
		if err := json.Unmarshal(projects, &list); err != nil {
			return err
		}
		var projectID int64
		for _, p := range list.Projects {
			if strings.EqualFold(p.Key, project) {
				projectID = p.ID
				break
			}
		}
		if projectID == 0 {
			return fmt.Errorf("project %q not found", project)
		}
		payload["project_id"] = projectID
		endpoint = fmt.Sprintf("%s/api/v1/projects/%d/items", strings.TrimRight(baseURL, "/"), projectID)
	}

	bodyBytes, _ := json.Marshal(payload)
	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("API returned %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}
	var created struct {
		ID      int64  `json:"id"`
		Number  int64  `json:"number"`
		Title   string `json:"title"`
		Key     string `json:"key"`
		Project string `json:"project_key"`
	}
	_ = json.Unmarshal(respBody, &created)
	key := created.Key
	if key == "" {
		key = created.Project
		if key == "" {
			key = "INBOX"
		}
		key = fmt.Sprintf("%s-%d", key, created.Number)
	}
	fmt.Printf("%s %s\n", key, created.Title)
	return nil
}

func apiGET(client *http.Client, url, token string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("API returned %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return body, nil
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
