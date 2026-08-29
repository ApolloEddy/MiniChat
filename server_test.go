package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func newTestHTTPServer(t *testing.T, dataDir string, maxUpload int64) (*ChatServer, *httptest.Server) {
	t.Helper()
	chat, err := NewChatServer(dataDir, maxUpload, 5000)
	if err != nil {
		t.Fatal(err)
	}
	web := fstest.MapFS{"index.html": {Data: []byte("ok")}}
	httpServer := httptest.NewServer(chat.Handler(web))
	t.Cleanup(httpServer.Close)
	return chat, httpServer
}

func sendText(t *testing.T, baseURL, user, text string) Message {
	t.Helper()
	body, err := json.Marshal(map[string]string{"user": user, "text": text})
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.Post(baseURL+"/api/messages", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusCreated {
		content, _ := io.ReadAll(response.Body)
		t.Fatalf("unexpected status %d: %s", response.StatusCode, content)
	}
	var message Message
	if err := json.NewDecoder(response.Body).Decode(&message); err != nil {
		t.Fatal(err)
	}
	return message
}

func TestLongTextRoundTripAndPersistence(t *testing.T) {
	dataDir := t.TempDir()
	_, server := newTestHTTPServer(t, dataDir, 2*1024*1024)
	longText := "hashes:\n" + strings.Repeat("0123456789abcdef", 50000)
	created := sendText(t, server.URL, "  Eddy\n", longText)
	if created.Text != longText {
		t.Fatal("message content changed during POST")
	}
	if created.User != "Eddy" {
		t.Fatalf("unexpected clean nickname: %q", created.User)
	}

	reloaded, err := NewChatServer(dataDir, 2*1024*1024, 5000)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.messages) != 1 || reloaded.messages[0].Text != longText {
		t.Fatal("persisted message did not round-trip exactly")
	}
}

func TestSSEBroadcast(t *testing.T) {
	_, server := newTestHTTPServer(t, t.TempDir(), 1024*1024)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	scanner := bufio.NewScanner(response.Body)
	for scanner.Scan() {
		if scanner.Text() == "event: ready" {
			break
		}
	}

	want := sendText(t, server.URL, "队员A", "abc123")
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") || line == "data: {}" {
			continue
		}
		var got Message
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &got); err != nil {
			t.Fatal(err)
		}
		if got.ID != want.ID || got.Text != want.Text {
			t.Fatalf("unexpected event: %#v", got)
		}
		return
	}
	t.Fatal("SSE stream ended before message arrived")
}

func TestFileUploadDownloadAndHash(t *testing.T) {
	dataDir := t.TempDir()
	_, server := newTestHTTPServer(t, dataDir, 1024*1024)
	fileContent := []byte("flag{local-transfer}\n0123456789")
	var requestBody bytes.Buffer
	writer := multipart.NewWriter(&requestBody)
	if err := writer.WriteField("user", "队员B"); err != nil {
		t.Fatal(err)
	}
	part, err := writer.CreateFormFile("file", "../../answer.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(fileContent); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	response, err := http.Post(server.URL+"/api/files", writer.FormDataContentType(), &requestBody)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusCreated {
		content, _ := io.ReadAll(response.Body)
		t.Fatalf("unexpected upload status %d: %s", response.StatusCode, content)
	}
	var message Message
	if err := json.NewDecoder(response.Body).Decode(&message); err != nil {
		t.Fatal(err)
	}
	if message.FileName != "answer.txt" {
		t.Fatalf("filename was not sanitized: %q", message.FileName)
	}
	if message.SHA256 != "d1d4e38a4b56b5ed70ba6f51af4b7db33904fc3ed0e8eb576aff03289940f00e" {
		t.Fatalf("unexpected SHA-256: %s", message.SHA256)
	}

	// Simulate a restart before downloading, so both metadata and file persistence are covered.
	reloaded, err := NewChatServer(dataDir, 1024*1024, 5000)
	if err != nil {
		t.Fatal(err)
	}
	restartedHTTP := httptest.NewServer(reloaded.Handler(fstest.MapFS{"index.html": {Data: []byte("ok")}}))
	defer restartedHTTP.Close()
	download, err := http.Get(restartedHTTP.URL + message.FileURL)
	if err != nil {
		t.Fatal(err)
	}
	defer download.Body.Close()
	got, err := io.ReadAll(download.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, fileContent) {
		t.Fatal("downloaded content changed")
	}
}

func TestRejectOversizedText(t *testing.T) {
	_, server := newTestHTTPServer(t, t.TempDir(), 1024*1024)
	body, _ := json.Marshal(map[string]string{"user": "A", "text": strings.Repeat("x", maxTextBytes+1)})
	response, err := http.Post(server.URL+"/api/messages", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusRequestEntityTooLarge && response.StatusCode != http.StatusBadRequest {
		t.Fatalf("unexpected status: %d", response.StatusCode)
	}
}

func TestMessageChunkMetadataAndIncrementalHistory(t *testing.T) {
	_, server := newTestHTTPServer(t, t.TempDir(), 1024*1024)
	uid := "00112233445566778899aabbccddeeff"
	body, err := json.Marshal(map[string]string{"uid": uid, "user": "队员A", "text": "first"})
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.Post(server.URL+"/api/messages", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	content, err := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("unexpected status %d: %s", response.StatusCode, content)
	}
	if bytes.Contains(content, []byte(`"id"`)) || !bytes.Contains(content, []byte(`"mid"`)) {
		t.Fatalf("message chunk did not expose MID correctly: %s", content)
	}
	var first Message
	if err := json.Unmarshal(content, &first); err != nil {
		t.Fatal(err)
	}
	if first.UID != uid || len(first.ID) != 32 || first.CreatedAt.IsZero() {
		t.Fatalf("incomplete message metadata: %#v", first)
	}

	second := sendText(t, server.URL, "队员B", "second")
	incremental, err := http.Get(server.URL + "/api/messages?after=" + first.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer incremental.Body.Close()
	var messages []Message
	if err := json.NewDecoder(incremental.Body).Decode(&messages); err != nil {
		t.Fatal(err)
	}
	if len(messages) != 1 || messages[0].ID != second.ID {
		t.Fatalf("unexpected incremental history: %#v", messages)
	}
}

func TestLegacyIDHistoryStillLoads(t *testing.T) {
	dataDir := t.TempDir()
	legacy := `{"id":"00112233445566778899aabbccddeeff","kind":"text","user":"旧版","text":"保留","createdAt":"2026-08-29T12:00:00Z"}` + "\n"
	if err := os.WriteFile(filepath.Join(dataDir, "messages.jsonl"), []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	chat, err := NewChatServer(dataDir, 1024*1024, 5000)
	if err != nil {
		t.Fatal(err)
	}
	if len(chat.messages) != 1 || chat.messages[0].ID != "00112233445566778899aabbccddeeff" {
		t.Fatalf("legacy history was not preserved: %#v", chat.messages)
	}
}

func TestHistoryIsBoundedByBytesAndCompacted(t *testing.T) {
	dataDir := t.TempDir()
	chat, server := newTestHTTPServer(t, dataDir, 1024*1024)
	chat.maxHistoryBytes = 32 * 1024
	for index := 0; index < 140; index++ {
		sendText(t, server.URL, "A", strings.Repeat("x", 1024))
	}
	chat.mu.RLock()
	retained := len(chat.messages)
	retainedBytes := chat.historyBytes
	chat.mu.RUnlock()
	if retained >= 140 || retainedBytes > chat.maxHistoryBytes+2048 {
		t.Fatalf("history was not bounded: count=%d bytes=%d", retained, retainedBytes)
	}
	info, err := os.Stat(filepath.Join(dataDir, "messages.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > 128*1024 {
		t.Fatalf("history file was not compacted: %d bytes", info.Size())
	}
}
