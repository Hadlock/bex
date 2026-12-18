package main

import (
	"encoding/json"
	"net/http"
)

const version = "0.3.0-bex"
const minAPIRevision = 19
const apiRevision = 23

func httpMux(s *server) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/control", getOnly(s.control))
	mux.HandleFunc("/api/data", getOnly(s.data))
	mux.HandleFunc("/bex/status", getOnly(func(w http.ResponseWriter, _ *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(s.status())
	}))
	return mux
}

func getOnly(handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
			return
		}
		handler(w, r)
	}
}
