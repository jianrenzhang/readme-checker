package main

import (
	"context"
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"time"
)

//go:embed web/*
var assets embed.FS

type checkRequest struct {
	Repository string `json:"repository"`
	Network    bool   `json:"network"`
}

func main() {
	repo := flag.String("repo", "", "GitHub public repository URL or owner/repo")
	addr := flag.String("addr", ":8080", "web server listen address")
	network := flag.Bool("network", false, "allow sandbox to download packages from the internet")
	flag.Parse()
	if *repo != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		report, err := check(ctx, *repo, *network)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		json.NewEncoder(os.Stdout).Encode(report)
		return
	}
	web, err := fs.Sub(assets, "web")
	if err != nil {
		log.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.Handle("GET /", http.FileServerFS(web))
	gate := make(chan struct{}, 1)
	mux.HandleFunc("POST /api/check", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		select {
		case gate <- struct{}{}:
			defer func() { <-gate }()
		default:
			writeError(w, http.StatusTooManyRequests, "已有检查正在运行，请稍后再试")
			return
		}
		var input checkRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&input); err != nil {
			writeError(w, http.StatusBadRequest, "请求格式错误")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 4*time.Minute)
		defer cancel()
		report, err := check(ctx, input.Repository, input.Network)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		json.NewEncoder(w).Encode(report)
	})
	log.Printf("README Check listening on %s", *addr)
	log.Fatal(http.ListenAndServe(*addr, mux))
}

func writeError(w http.ResponseWriter, status int, message string) {
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": message})
}
