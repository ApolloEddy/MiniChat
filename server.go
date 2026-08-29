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
	"net"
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
const defaultMaxHistoryBytes = 64 * 1024 * 1024

type Message struct {
	ID        string    `json:"mid"`
	UID       string    `json:"uid,omitempty"`
	Kind      string    `json:"kind"`
	User      string    `json:"user"`
	Text      string    `json:"text,omitempty"`
	FileName  string    `json:"fileName,omitempty"`
	FileURL   string    `json:"fileUrl,omitempty"`
	FileSize  int64     `json:"fileSize,omitempty"`
	SHA256    string    `json:"sha256,omitempty"`
	SenderIP  string    `json:"senderIp,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

type ChatServer struct {
	dataDir         string
	uploadsDir      string
	historyPath     string
	maxUpload       int64
	maxHistory      int
	maxHistoryBytes int64

	mu               sync.RWMutex
	messages         []Message
	historyBytes     int64
	persistedRecords int
	subscribers      map[chan serverEvent]struct{}
	uploadSlots      chan struct{}
}

type serverEvent struct {
	id      string
	payload []byte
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
		dataDir:         absDataDir,
		uploadsDir:      uploadsDir,
		historyPath:     filepath.Join(absDataDir, "messages.jsonl"),
		maxUpload:       maxUpload,
		maxHistory:      maxHistory,
		maxHistoryBytes: defaultMaxHistoryBytes,
		subscribers:     make(map[chan serverEvent]struct{}),
		uploadSlots:     make(chan struct{}, 8),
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

func (s *ChatServer) handleMessageList(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	start := 0
	after := strings.TrimSpace(r.URL.Query().Get("after"))
	if after != "" {
		found := false
		for index := len(s.messages) - 1; index >= 0; index-- {
			if s.messages[index].ID == after {
				start = index + 1
				found = true
				break
			}
		}
		// If the client's cursor has fallen out of retained history, return the
		// complete retained window so the browser can resynchronise safely.
		if !found {
			start = 0
		}
	}
	messages := append([]Message(nil), s.messages[start:]...)
	s.mu.RUnlock()
	writeJSON(w, http.StatusOK, messages)
}

func (s *ChatServer) handleMessageCreate(w http.ResponseWriter, r *http.Request) {
	// JSON escaping can make a valid 1 MiB text value several times larger on the wire.
	r.Body = http.MaxBytesReader(w, r.Body, maxTextBytes*6+64*1024)
	defer r.Body.Close()

	var request struct {
		UID  string `json:"uid"`
		User string `json:"user"`
		Text string `json:"text"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "文本不能超过 1 MiB")
			return
		}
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
		UID:       cleanUID(request.UID),
		Kind:      "text",
		User:      cleanNickname(request.User),
		Text:      request.Text,
		SenderIP:  remoteIP(r),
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

	events := make(chan serverEvent, 128)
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
		case event, open := <-events:
			if !open {
				return
			}
			if _, err := fmt.Fprintf(w, "id: %s\nevent: message\ndata: %s\n\n", event.id, event.payload); err != nil {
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
	select {
	case s.uploadSlots <- struct{}{}:
		defer func() { <-s.uploadSlots }()
	default:
		w.Header().Set("Retry-After", "2")
		writeError(w, http.StatusTooManyRequests, "同时上传的文件过多，请稍后重试")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, s.maxUpload+1024*1024)
	defer r.Body.Close()
	reader, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "文件上传格式不正确")
		return
	}

	var user string
	var uid string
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
		case "uid":
			content, readErr := io.ReadAll(io.LimitReader(part, 129))
			_ = part.Close()
			if readErr != nil || len(content) > 128 {
				writeError(w, http.StatusBadRequest, "UID 格式不正确")
				return
			}
			uid = string(content)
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
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				writeError(w, http.StatusRequestEntityTooLarge, "文件超过大小限制")
				return
			}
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
		UID:       cleanUID(uid),
		Kind:      "file",
		User:      cleanNickname(user),
		FileName:  originalName,
		FileURL:   "/api/files/" + id,
		FileSize:  fileSize,
		SHA256:    digest,
		SenderIP:  remoteIP(r),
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
	s.historyBytes += int64(len(payload) + 1)
	s.persistedRecords++
	s.trimHistoryLocked()
	if s.persistedRecords > s.compactionThreshold() {
		if compactErr := s.compactHistoryLocked(); compactErr != nil {
			// The just-appended message is already durable in the original JSONL.
			// Compaction failure must not turn a successful send into a false error.
			log.Printf("压缩历史记录失败，将稍后重试：%v", compactErr)
		}
	}
	event := serverEvent{id: message.ID, payload: payload}
	for subscriber := range s.subscribers {
		select {
		case subscriber <- event:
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
		payload, marshalErr := json.Marshal(message)
		if marshalErr != nil {
			continue
		}
		s.messages = append(s.messages, message)
		s.historyBytes += int64(len(payload) + 1)
		s.persistedRecords++
		s.trimHistoryLocked()
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("读取历史记录：%w", err)
	}
	if s.persistedRecords > s.compactionThreshold() {
		if err := s.compactHistoryLocked(); err != nil {
			log.Printf("启动时压缩历史记录失败：%v", err)
		}
	}
	return nil
}

func (s *ChatServer) trimHistoryLocked() {
	for len(s.messages) > 1 && (len(s.messages) > s.maxHistory || s.historyBytes > s.maxHistoryBytes) {
		removed := s.messages[0]
		payload, _ := json.Marshal(removed)
		s.historyBytes -= int64(len(payload) + 1)
		s.messages[0] = Message{}
		s.messages = s.messages[1:]
		if removed.Kind == "file" && removed.ID != "" {
			if err := os.Remove(filepath.Join(s.uploadsDir, removed.ID)); err != nil && !errors.Is(err, os.ErrNotExist) {
				log.Printf("清理过期文件 %s 失败：%v", removed.ID, err)
			}
		}
	}
}

func (s *ChatServer) compactionThreshold() int {
	retained := len(s.messages)
	extra := retained / 4
	if extra < 64 {
		extra = 64
	}
	return retained + extra
}

func (s *ChatServer) compactHistoryLocked() error {
	temporary, err := os.CreateTemp(s.dataDir, ".messages-*.tmp")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if err := temporary.Chmod(0600); err != nil {
		_ = temporary.Close()
		return err
	}
	encoder := json.NewEncoder(temporary)
	for _, message := range s.messages {
		if err := encoder.Encode(message); err != nil {
			_ = temporary.Close()
			return err
		}
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	if err := replaceFile(temporaryPath, s.historyPath); err != nil {
		return err
	}
	s.persistedRecords = len(s.messages)
	return nil
}

// UnmarshalJSON accepts the old "id" field so existing MiniChat history files
// survive the transition to the explicit Message Chunk field name "mid".
func (m *Message) UnmarshalJSON(data []byte) error {
	type MessageAlias Message
	var decoded struct {
		MessageAlias
		LegacyID string `json:"id"`
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*m = Message(decoded.MessageAlias)
	if m.ID == "" {
		m.ID = decoded.LegacyID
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

func cleanUID(input string) string {
	input = strings.ToLower(strings.TrimSpace(input))
	if len(input) == 32 {
		if _, err := hex.DecodeString(input); err == nil {
			return input
		}
	}
	return newID()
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

func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil {
		return host
	}
	return strings.TrimSpace(r.RemoteAddr)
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
