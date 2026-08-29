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
	mu           sync.RWMutex
	address      string
	boundAddress string
	handler      http.Handler
	server       *http.Server
	cancel       context.CancelFunc
	running      bool
	lastError    string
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
		s.lastError = err.Error()
		return err
	}
	baseContext, cancel := context.WithCancel(context.Background())
	server := &http.Server{
		Handler:           s.handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       90 * time.Second,
		MaxHeaderBytes:    64 * 1024,
		BaseContext: func(net.Listener) context.Context {
			return baseContext
		},
	}
	s.server = server
	s.cancel = cancel
	s.boundAddress = listener.Addr().String()
	s.running = true
	s.lastError = ""
	go func() {
		err := server.Serve(listener)
		cancel()
		s.mu.Lock()
		if s.server == server {
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				s.lastError = err.Error()
			}
			s.running = false
			s.server = nil
			s.cancel = nil
		}
		s.mu.Unlock()
	}()
	return nil
}

func (s *ManagedHTTPServer) Stop(ctx context.Context) error {
	s.mu.RLock()
	server := s.server
	cancel := s.cancel
	s.mu.RUnlock()
	if server == nil {
		return nil
	}
	if cancel != nil {
		cancel()
	}
	if err := server.Shutdown(ctx); err != nil {
		_ = server.Close()
		return err
	}
	return nil
}

func (s *ManagedHTTPServer) Address() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.boundAddress != "" {
		return s.boundAddress
	}
	return s.address
}

func (s *ManagedHTTPServer) LastError() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lastError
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
		if r.Method != http.MethodGet {
			if r.Header.Get("Content-Type") != "application/json" {
				writeError(w, http.StatusUnsupportedMediaType, "控制请求必须使用 application/json")
				return
			}
			if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
				writeError(w, http.StatusForbidden, "拒绝跨来源控制请求")
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

func (a *AdminController) handleStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"version":     version,
		"teamRunning": a.teamServer.Running(),
		"teamError":   a.teamServer.LastError(),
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
		rollbackError := a.network.Restore(ctx)
		detail := "团队端口无法监听，网卡配置已自动回滚：" + err.Error()
		if rollbackError != nil {
			detail += "；网卡回滚也失败：" + rollbackError.Error()
		}
		writeError(w, http.StatusConflict, detail)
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
		writeError(w, http.StatusConflict, "团队端口无法监听："+err.Error())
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
