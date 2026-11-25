package main

import (
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}

	return fallback
}

func main() {
	base := strings.TrimRight(env("PROMETHEUS_URL", "http://host.docker.internal:9090"), "/")

	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		log.Fatal("invalid PROMETHEUS_URL")
	}

	a, err := newAPI(prometheus{base: base, client: &http.Client{Timeout: 5 * time.Second}})
	if err != nil {
		log.Fatal(err)
	}

	server := &http.Server{Addr: ":8080", Handler: a, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
	log.Print("stats API listening on :8080")
	log.Fatal(server.ListenAndServe())
}
