package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"
)

type ManagedHTTPServer struct {
	mu      sync.RWMutex
	address string
	handler http.Handler
	server  *http.Server
	running bool
}

func NewManagedHTTPServer(address string, handler http.Handler) *ManagedHTTPServer {
	return &ManagedHTTPServer{address: address, handler: handler}
}

func (s *ManagedHTTPServer) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return nil
	}
	listener, err := net.Listen("tcp", s.address)
	if err != nil {
		return err
	}
	server := &http.Server{
		Handler:           s.handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       90 * time.Second,
	}
	s.server = server
	s.running = true
	go func() {
		_ = server.Serve(listener)
		s.mu.Lock()
		if s.server == server {
			s.running = false
			s.server = nil
		}
		s.mu.Unlock()
	}()
	return nil
}

func (s *ManagedHTTPServer) Stop(ctx context.Context) error {
	s.mu.RLock()
	server := s.server
	s.mu.RUnlock()
	if server == nil {
		return nil
	}
	return server.Shutdown(ctx)
}

func (s *ManagedHTTPServer) Running() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.running
}

type AdminController struct {
	network    *NetworkManager
	teamServer *ManagedHTTPServer
	teamURL    string
	shutdown   func()
}

func NewAdminController(network *NetworkManager, teamServer *ManagedHTTPServer, teamURL string, shutdown func()) *AdminController {
	return &AdminController{network: network, teamServer: teamServer, teamURL: teamURL, shutdown: shutdown}
}

func (a *AdminController) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/admin/status", a.handleStatus)
	mux.HandleFunc("POST /api/admin/configure", a.handleConfigure)
	mux.HandleFunc("POST /api/admin/repair", a.handleRepair)
	mux.HandleFunc("POST /api/admin/restore", a.handleRestore)
	mux.HandleFunc("POST /api/admin/auto-repair", a.handleAutoRepair)
	mux.HandleFunc("POST /api/admin/shutdown", a.handleShutdown)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil || !net.ParseIP(host).IsLoopback() {
			http.NotFound(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (a *AdminController) handleStatus(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if a.network.View().Active {
		_ = a.network.Refresh(ctx)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"version":     version,
		"teamRunning": a.teamServer.Running(),
		"teamURL":     a.teamURL,
		"network":     a.network.View(),
	})
}

func (a *AdminController) handleConfigure(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Adapter string `json:"adapter"`
	}
	if err := decodeAdminJSON(w, r, &request); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	if err := a.network.Configure(ctx, request.Adapter); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if err := a.teamServer.Start(); err != nil {
		writeError(w, http.StatusInternalServerError, "团队服务启动失败："+err.Error())
		return
	}
	a.handleStatus(w, r)
}

func (a *AdminController) handleRepair(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	if err := a.network.Repair(ctx); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if err := a.teamServer.Start(); err != nil {
		writeError(w, http.StatusInternalServerError, "团队服务启动失败："+err.Error())
		return
	}
	a.handleStatus(w, r)
}

func (a *AdminController) handleRestore(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	_ = a.teamServer.Stop(ctx)
	if err := a.network.Restore(ctx); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	a.handleStatus(w, r)
}

func (a *AdminController) handleAutoRepair(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Enabled bool `json:"enabled"`
	}
	if err := decodeAdminJSON(w, r, &request); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := a.network.SetAutoRepair(request.Enabled); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	a.handleStatus(w, r)
}

func (a *AdminController) handleShutdown(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "shutting-down"})
	go func() {
		time.Sleep(250 * time.Millisecond)
		a.shutdown()
	}()
}

func decodeAdminJSON(w http.ResponseWriter, r *http.Request, target any) error {
	if r.Header.Get("Content-Type") != "application/json" {
		return errors.New("请求必须使用 application/json")
	}
	defer r.Body.Close()
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return errors.New("请求格式不正确")
	}
	return ensureJSONEnds(decoder)
}
