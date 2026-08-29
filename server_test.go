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
