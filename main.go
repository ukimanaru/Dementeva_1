package main

import (
	"bufio"
	"errors"
	"expense-tracker/internal/handlers"
	"expense-tracker/internal/repository"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
)

func loadEnv() error {
	f, err := os.Open(".env")
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if ok && os.Getenv(strings.TrimSpace(k)) == "" {
			if err = os.Setenv(strings.TrimSpace(k), strings.Trim(strings.TrimSpace(v), "\"'")); err != nil {
				return err
			}
		}
	}
	return s.Err()
}
func main() {
	if err := loadEnv(); err != nil {
		log.Fatal(err)
	}
	port, path, secret := os.Getenv("PORT"), os.Getenv("DB_PATH"), os.Getenv("SESSION_SECRET")
	if port == "" || path == "" || len(secret) < 32 {
		log.Fatal("Укажите PORT, DB_PATH и SESSION_SECRET (не менее 32 символов) в .env")
	}
	repo, err := repository.NewExpenseRepository(path)
	if err != nil {
		log.Fatal(err)
	}
	defer repo.Close()
	app, err := handlers.New(repo, secret)
	if err != nil {
		log.Fatal(err)
	}
	server := &http.Server{Addr: "127.0.0.1:" + port, Handler: app.Routes(), ReadHeaderTimeout: 5 * time.Second}
	log.Printf("Сервер запущен: http://localhost:%s", port)
	log.Fatal(server.ListenAndServe())
}
