package main

import (
	"bufio"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const maxTextBytes = 1024 * 1024

type Message struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	User      string    `json:"user"`
	Text      string    `json:"text,omitempty"`
	FileName  string    `json:"fileName,omitempty"`
	FileURL   string    `json:"fileUrl,omitempty"`
	FileSize  int64     `json:"fileSize,omitempty"`
	SHA256    string    `json:"sha256,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

type ChatServer struct {
	dataDir     string
	uploadsDir  string
	historyPath string
	maxUpload   int64
	maxHistory  int

	mu          sync.RWMutex
	messages    []Message
	subscribers map[chan []byte]struct{}
}

func NewChatServer(dataDir string, maxUpload int64, maxHistory int) (*ChatServer, error) {
	if maxUpload <= 0 || maxHistory <= 0 {
		return nil, errors.New("maxUpload 和 maxHistory 必须大于零")
	}
	absDataDir, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, fmt.Errorf("解析数据目录：%w", err)
	}
	uploadsDir := filepath.Join(absDataDir, "uploads")
	if err := os.MkdirAll(uploadsDir, 0700); err != nil {
		return nil, fmt.Errorf("创建数据目录：%w", err)
	}

	server := &ChatServer{
		dataDir:     absDataDir,
		uploadsDir:  uploadsDir,
		historyPath: filepath.Join(absDataDir, "messages.jsonl"),
		maxUpload:   maxUpload,
		maxHistory:  maxHistory,
		subscribers: make(map[chan []byte]struct{}),
	}
	if err := server.loadHistory(); err != nil {
		return nil, err
	}
	return server, nil
}

func (s *ChatServer) Handler(webRoot fs.FS) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /api/messages", s.handleMessageList)
	mux.HandleFunc("POST /api/messages", s.handleMessageCreate)
	mux.HandleFunc("GET /api/events", s.handleEvents)
	mux.HandleFunc("POST /api/files", s.handleFileUpload)
	mux.HandleFunc("GET /api/files/", s.handleFileDownload)
	mux.Handle("GET /", http.FileServer(http.FS(webRoot)))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'")
		mux.ServeHTTP(w, r)
	})
}

func (s *ChatServer) handleMessageList(w http.ResponseWriter, _ *http.Request) {
	s.mu.RLock()
	messages := append([]Message(nil), s.messages...)
	s.mu.RUnlock()
	writeJSON(w, http.StatusOK, messages)
}

func (s *ChatServer) handleMessageCreate(w http.ResponseWriter, r *http.Request) {
	// JSON escaping can make a valid 1 MiB text value several times larger on the wire.
	r.Body = http.MaxBytesReader(w, r.Body, maxTextBytes*6+64*1024)
	defer r.Body.Close()

	var request struct {
		User string `json:"user"`
		Text string `json:"text"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		writeError(w, http.StatusBadRequest, "消息格式不正确")
		return
	}
	if err := ensureJSONEnds(decoder); err != nil {
		writeError(w, http.StatusBadRequest, "请求中只能包含一条消息")
		return
	}
	if !utf8.ValidString(request.Text) || len(request.Text) > maxTextBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "文本不能超过 1 MiB")
		return
	}
	if strings.TrimSpace(request.Text) == "" {
		writeError(w, http.StatusBadRequest, "消息不能为空")
		return
	}

	message := Message{
		ID:        newID(),
		Kind:      "text",
		User:      cleanNickname(request.User),
		Text:      request.Text,
		CreatedAt: time.Now().UTC(),
	}
	if err := s.appendMessage(message); err != nil {
		log.Printf("保存消息失败：%v", err)
		writeError(w, http.StatusInternalServerError, "消息保存失败")
		return
	}
	writeJSON(w, http.StatusCreated, message)
}

func (s *ChatServer) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "当前连接不支持实时推送")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	events := make(chan []byte, 128)
	s.mu.Lock()
	s.subscribers[events] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		if _, exists := s.subscribers[events]; exists {
			delete(s.subscribers, events)
			close(events)
		}
		s.mu.Unlock()
	}()

	_, _ = io.WriteString(w, "event: ready\ndata: {}\n\n")
	flusher.Flush()
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case payload, open := <-events:
			if !open {
				return
			}
			if _, err := fmt.Fprintf(w, "event: message\ndata: %s\n\n", payload); err != nil {
				return
			}
			flusher.Flush()
		case <-ticker.C:
			if _, err := io.WriteString(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (s *ChatServer) handleFileUpload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, s.maxUpload+1024*1024)
	defer r.Body.Close()
	reader, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "文件上传格式不正确")
		return
	}

	var user string
	var originalName string
	var tempPath string
	var fileSize int64
	var digest string
	defer func() {
		if tempPath != "" {
			_ = os.Remove(tempPath)
		}
	}()

	for {
		part, partErr := reader.NextPart()
		if partErr == io.EOF {
			break
		}
		if partErr != nil {
			writeError(w, http.StatusBadRequest, "读取上传内容失败")
			return
		}

		switch part.FormName() {
		case "user":
			content, readErr := io.ReadAll(io.LimitReader(part, 4097))
			_ = part.Close()
			if readErr != nil || len(content) > 4096 {
				writeError(w, http.StatusBadRequest, "昵称格式不正确")
				return
			}
			user = string(content)
		case "file":
			if tempPath != "" {
				_ = part.Close()
				writeError(w, http.StatusBadRequest, "每次只能上传一个文件")
				return
			}
			originalName = cleanFilename(part.FileName())
			if originalName == "" {
				_ = part.Close()
				writeError(w, http.StatusBadRequest, "文件名无效")
				return
			}
			temp, createErr := os.CreateTemp(s.uploadsDir, ".upload-*")
			if createErr != nil {
				_ = part.Close()
				writeError(w, http.StatusInternalServerError, "无法创建临时文件")
				return
			}
			tempPath = temp.Name()
			hasher := sha256.New()
			fileSize, err = io.Copy(io.MultiWriter(temp, hasher), io.LimitReader(part, s.maxUpload+1))
			closeErr := temp.Close()
			_ = part.Close()
			if err != nil || closeErr != nil {
				writeError(w, http.StatusInternalServerError, "保存文件失败")
				return
			}
			if fileSize > s.maxUpload {
				writeError(w, http.StatusRequestEntityTooLarge, "文件超过大小限制")
				return
			}
			digest = hex.EncodeToString(hasher.Sum(nil))
		default:
			_ = part.Close()
		}
	}

	if tempPath == "" {
		writeError(w, http.StatusBadRequest, "没有找到文件")
		return
	}

	id := newID()
	finalPath := filepath.Join(s.uploadsDir, id)
	if err := os.Rename(tempPath, finalPath); err != nil {
		writeError(w, http.StatusInternalServerError, "保存文件失败")
		return
	}
	tempPath = ""
	_ = os.Chmod(finalPath, 0600)

	message := Message{
		ID:        id,
		Kind:      "file",
		User:      cleanNickname(user),
		FileName:  originalName,
		FileURL:   "/api/files/" + id,
		FileSize:  fileSize,
		SHA256:    digest,
		CreatedAt: time.Now().UTC(),
	}
	if err := s.appendMessage(message); err != nil {
		_ = os.Remove(finalPath)
		log.Printf("保存文件消息失败：%v", err)
		writeError(w, http.StatusInternalServerError, "文件记录保存失败")
		return
	}
	writeJSON(w, http.StatusCreated, message)
}

func (s *ChatServer) handleFileDownload(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/files/")
	if len(id) != 32 {
		http.NotFound(w, r)
		return
	}
	if _, err := hex.DecodeString(id); err != nil {
		http.NotFound(w, r)
		return
	}

	s.mu.RLock()
	var message *Message
	for index := len(s.messages) - 1; index >= 0; index-- {
		if s.messages[index].ID == id && s.messages[index].Kind == "file" {
			copyOfMessage := s.messages[index]
			message = &copyOfMessage
			break
		}
	}
	s.mu.RUnlock()
	if message == nil {
		http.NotFound(w, r)
		return
	}

	file, err := os.Open(filepath.Join(s.uploadsDir, id))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}

	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": message.FileName})
	w.Header().Set("Content-Disposition", disposition)
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeContent(w, r, message.FileName, info.ModTime(), file)
}

func (s *ChatServer) appendMessage(message Message) error {
	payload, err := json.Marshal(message)
	if err != nil {
		return err
	}

	s.mu.Lock()
	file, err := os.OpenFile(s.historyPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	_, writeErr := file.Write(append(payload, '\n'))
	syncErr := file.Sync()
	closeErr := file.Close()
	if writeErr != nil || syncErr != nil || closeErr != nil {
		s.mu.Unlock()
		return errors.Join(writeErr, syncErr, closeErr)
	}

	s.messages = append(s.messages, message)
	if len(s.messages) > s.maxHistory {
		s.messages = append([]Message(nil), s.messages[len(s.messages)-s.maxHistory:]...)
	}
	for subscriber := range s.subscribers {
		select {
		case subscriber <- payload:
		default:
			close(subscriber)
			delete(s.subscribers, subscriber)
		}
	}
	s.mu.Unlock()
	return nil
}

func (s *ChatServer) loadHistory() error {
	file, err := os.Open(s.historyPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("打开历史记录：%w", err)
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), maxTextBytes*6+128*1024)
	for scanner.Scan() {
		var message Message
		if err := json.Unmarshal(scanner.Bytes(), &message); err != nil {
			log.Printf("跳过一条损坏的历史记录：%v", err)
			continue
		}
		if message.ID == "" || (message.Kind != "text" && message.Kind != "file") {
			continue
		}
		s.messages = append(s.messages, message)
		if len(s.messages) > s.maxHistory {
			s.messages = append([]Message(nil), s.messages[len(s.messages)-s.maxHistory:]...)
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("读取历史记录：%w", err)
	}
	return nil
}

func cleanNickname(input string) string {
	input = strings.TrimSpace(input)
	var builder strings.Builder
	count := 0
	for _, character := range input {
		if unicode.IsControl(character) {
			continue
		}
		if count == 40 {
			break
		}
		builder.WriteRune(character)
		count++
	}
	result := strings.TrimSpace(builder.String())
	if result == "" {
		return "匿名"
	}
	return result
}

func cleanFilename(input string) string {
	input = strings.ReplaceAll(input, "\\", "/")
	input = path.Base(input)
	input = strings.TrimSpace(input)
	var builder strings.Builder
	for _, character := range input {
		if unicode.IsControl(character) || character == '/' || character == '\\' {
			continue
		}
		builder.WriteRune(character)
		if builder.Len() >= 240 {
			break
		}
	}
	result := strings.TrimSpace(builder.String())
	if result == "." || result == ".." {
		return ""
	}
	return result
}

func ensureJSONEnds(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("extra JSON value")
		}
		return err
	}
	return nil
}

func newID() string {
	buffer := make([]byte, 16)
	if _, err := rand.Read(buffer); err != nil {
		panic("系统随机数生成失败：" + err.Error())
	}
	return hex.EncodeToString(buffer)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{
		"error":  http.StatusText(status),
		"detail": message,
		"status": strconv.Itoa(status),
	})
}
