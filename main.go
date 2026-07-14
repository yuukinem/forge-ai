package main

import (
	"embed"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"time"
)

//go:embed web/*
var webFiles embed.FS

func main() {
	addr := flag.String("addr", envOr("ADDR", "127.0.0.1:8080"), "HTTP listen address")
	dataFile := flag.String("data", envOr("DATA_FILE", "data/accounts.json"), "account data file")
	flag.Parse()

	store, err := NewStore(*dataFile)
	if err != nil {
		log.Fatalf("初始化数据存储失败: %v", err)
	}

	static, err := fs.Sub(webFiles, "web")
	if err != nil {
		log.Fatalf("加载前端资源失败: %v", err)
	}

	app := NewApp(store, Config{
		BaseURL:     envOr("APPLEEMAIL_BASE_URL", "https://www.appleemail.top"),
		APIPassword: os.Getenv("APPLEEMAIL_API_PASSWORD"),
		HTTPClient:  &http.Client{Timeout: 35 * time.Second},
	})

	mux := http.NewServeMux()
	app.RegisterRoutes(mux)
	mux.Handle("/", http.FileServer(http.FS(static)))

	server := &http.Server{
		Addr:              *addr,
		Handler:           securityHeaders(mux),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       20 * time.Second,
		WriteTimeout:      3 * time.Minute,
		IdleTimeout:       60 * time.Second,
	}

	fmt.Printf("AppleEmail 批量取件已启动：http://%s\n", *addr)
	log.Fatal(server.ListenAndServe())
}

func envOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; script-src 'self'; img-src 'self' data:; connect-src 'self'")
		next.ServeHTTP(w, r)
	})
}
