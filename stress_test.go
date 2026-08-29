package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func requireStress(t *testing.T) {
	t.Helper()
	if os.Getenv("MINICHAT_STRESS") != "1" {
		t.Skip("set MINICHAT_STRESS=1 to run stress tests")
	}
}

func postStressText(client *http.Client, baseURL, uid, user, text string) (Message, error) {
	body, err := json.Marshal(map[string]string{"uid": uid, "user": user, "text": text})
	if err != nil {
		return Message{}, err
	}
	response, err := client.Post(baseURL+"/api/messages", "application/json", bytes.NewReader(body))
	if err != nil {
		return Message{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusCreated {
		content, _ := io.ReadAll(response.Body)
		return Message{}, fmt.Errorf("status %d: %s", response.StatusCode, content)
	}
	var message Message
	if err := json.NewDecoder(response.Body).Decode(&message); err != nil {
		return Message{}, err
	}
	return message, nil
}

func TestStressConcurrentMessagesAndPersistence(t *testing.T) {
	requireStress(t)
	dataDir := t.TempDir()
	chat, server := newTestHTTPServer(t, dataDir, 4*1024*1024)
	const workers = 24
	const messagesPerWorker = 100
	client := &http.Client{Transport: &http.Transport{
		MaxIdleConns:        workers * 2,
		MaxIdleConnsPerHost: workers * 2,
	}}

	start := time.Now()
	var wait sync.WaitGroup
	var ids sync.Map
	errorsFound := make(chan error, workers)
	for worker := 0; worker < workers; worker++ {
		wait.Add(1)
		go func(worker int) {
			defer wait.Done()
			uid := fmt.Sprintf("%032x", worker+1)
			for sequence := 0; sequence < messagesPerWorker; sequence++ {
				text := fmt.Sprintf("worker=%02d sequence=%03d hash=%s", worker, sequence, bytes.Repeat([]byte("a"), 256))
				message, err := postStressText(client, server.URL, uid, fmt.Sprintf("W%02d", worker), text)
				if err != nil {
					errorsFound <- err
					return
				}
				if message.UID != uid || len(message.ID) != 32 {
					errorsFound <- fmt.Errorf("invalid metadata: %#v", message)
					return
				}
				if _, duplicated := ids.LoadOrStore(message.ID, struct{}{}); duplicated {
					errorsFound <- fmt.Errorf("duplicate MID: %s", message.ID)
					return
				}
			}
		}(worker)
	}
	wait.Wait()
	close(errorsFound)
	for err := range errorsFound {
		t.Fatal(err)
	}

	total := workers * messagesPerWorker
	elapsed := time.Since(start)
	chat.mu.RLock()
	retained := len(chat.messages)
	chat.mu.RUnlock()
	if retained != total {
		t.Fatalf("lost messages in memory: got %d want %d", retained, total)
	}
	reloaded, err := NewChatServer(dataDir, 4*1024*1024, 5000)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.messages) != total {
		t.Fatalf("lost messages after restart: got %d want %d", len(reloaded.messages), total)
	}
	t.Logf("concurrent messages: %d in %v (%.1f msg/s), no duplicate MID, restart retained all", total, elapsed, float64(total)/elapsed.Seconds())
}

func TestStressSSEFanoutAndRapidReconnect(t *testing.T) {
	requireStress(t)
	chat, server := newTestHTTPServer(t, t.TempDir(), 1024*1024)
	const clients = 20
	const messages = 200
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ready := make(chan struct{}, clients)
	counts := make([]int, clients)
	var countsMu sync.Mutex
	var readers sync.WaitGroup

	for index := 0; index < clients; index++ {
		readers.Add(1)
		go func(index int) {
			defer readers.Done()
			request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/api/events", nil)
			if err != nil {
				return
			}
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				return
			}
			defer response.Body.Close()
			scanner := bufio.NewScanner(response.Body)
			announced := false
			for scanner.Scan() {
				line := scanner.Text()
				if line == "event: ready" && !announced {
					announced = true
					ready <- struct{}{}
				}
				if len(line) > 6 && line[:6] == "data: " && line != "data: {}" {
					countsMu.Lock()
					counts[index]++
					countsMu.Unlock()
				}
			}
		}(index)
	}
	for index := 0; index < clients; index++ {
		select {
		case <-ready:
		case <-time.After(5 * time.Second):
			t.Fatal("SSE clients did not all become ready")
		}
	}

	start := time.Now()
	for index := 0; index < messages; index++ {
		if _, err := postStressText(http.DefaultClient, server.URL, "00112233445566778899aabbccddeeff", "sender", fmt.Sprintf("event-%03d", index)); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		countsMu.Lock()
		complete := true
		for _, count := range counts {
			if count != messages {
				complete = false
				break
			}
		}
		countsMu.Unlock()
		if complete {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("SSE fanout incomplete: %v", counts)
		}
		time.Sleep(10 * time.Millisecond)
	}
	fanoutElapsed := time.Since(start)
	cancel()
	readers.Wait()

	for attempt := 0; attempt < 100; attempt++ {
		reconnectContext, reconnectCancel := context.WithTimeout(context.Background(), time.Second)
		request, err := http.NewRequestWithContext(reconnectContext, http.MethodGet, server.URL+"/api/events", nil)
		if err != nil {
			t.Fatal(err)
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			reconnectCancel()
			t.Fatal(err)
		}
		scanner := bufio.NewScanner(response.Body)
		for scanner.Scan() {
			if scanner.Text() == "event: ready" {
				break
			}
		}
		_ = response.Body.Close()
		reconnectCancel()
	}
	leakDeadline := time.Now().Add(2 * time.Second)
	for {
		chat.mu.RLock()
		remaining := len(chat.subscribers)
		chat.mu.RUnlock()
		if remaining == 0 {
			break
		}
		if time.Now().After(leakDeadline) {
			t.Fatalf("SSE subscribers leaked after reconnects: %d", remaining)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Logf("SSE fanout: %d messages to %d clients (%d deliveries) in %v; 100 reconnects left no subscribers", messages, clients, messages*clients, fanoutElapsed)
}

func TestStressConcurrentFileTransfer(t *testing.T) {
	requireStress(t)
	_, server := newTestHTTPServer(t, t.TempDir(), 8*1024*1024)
	const workers = 4
	const filesPerWorker = 4
	content := bytes.Repeat([]byte("MiniChat-stress-payload-"), 48*1024)
	expectedDigest := sha256.Sum256(content)
	start := time.Now()
	var wait sync.WaitGroup
	errorsFound := make(chan error, workers)

	for worker := 0; worker < workers; worker++ {
		wait.Add(1)
		go func(worker int) {
			defer wait.Done()
			for sequence := 0; sequence < filesPerWorker; sequence++ {
				var requestBody bytes.Buffer
				writer := multipart.NewWriter(&requestBody)
				_ = writer.WriteField("uid", fmt.Sprintf("%032x", worker+1))
				_ = writer.WriteField("user", fmt.Sprintf("F%02d", worker))
				part, err := writer.CreateFormFile("file", fmt.Sprintf("payload-%02d-%02d.bin", worker, sequence))
				if err != nil {
					errorsFound <- err
					return
				}
				if _, err := part.Write(content); err != nil {
					errorsFound <- err
					return
				}
				_ = writer.Close()
				response, err := http.Post(server.URL+"/api/files", writer.FormDataContentType(), &requestBody)
				if err != nil {
					errorsFound <- err
					return
				}
				if response.StatusCode != http.StatusCreated {
					body, _ := io.ReadAll(response.Body)
					_ = response.Body.Close()
					errorsFound <- fmt.Errorf("upload status %d: %s", response.StatusCode, body)
					return
				}
				var message Message
				err = json.NewDecoder(response.Body).Decode(&message)
				_ = response.Body.Close()
				if err != nil {
					errorsFound <- err
					return
				}
				if message.SHA256 != hex.EncodeToString(expectedDigest[:]) {
					errorsFound <- fmt.Errorf("hash mismatch: %s", message.SHA256)
					return
				}
				download, err := http.Get(server.URL + message.FileURL)
				if err != nil {
					errorsFound <- err
					return
				}
				downloadedDigest := sha256.New()
				_, copyErr := io.Copy(downloadedDigest, download.Body)
				_ = download.Body.Close()
				if copyErr != nil || !bytes.Equal(downloadedDigest.Sum(nil), expectedDigest[:]) {
					errorsFound <- fmt.Errorf("download verification failed: %v", copyErr)
					return
				}
			}
		}(worker)
	}
	wait.Wait()
	close(errorsFound)
	for err := range errorsFound {
		t.Fatal(err)
	}
	elapsed := time.Since(start)
	totalBytes := int64(len(content) * workers * filesPerWorker * 2) // upload + download
	t.Logf("file transfer: %d files, %.1f MiB verified in %v (%.1f MiB/s aggregate)", workers*filesPerWorker, float64(totalBytes)/(1024*1024), elapsed, float64(totalBytes)/(1024*1024)/elapsed.Seconds())
}

type repeatingReader struct {
	pattern []byte
	offset  int
}

func (r *repeatingReader) Read(buffer []byte) (int, error) {
	for index := range buffer {
		buffer[index] = r.pattern[r.offset]
		r.offset = (r.offset + 1) % len(r.pattern)
	}
	return len(buffer), nil
}

func TestStressLargeStreamingFile(t *testing.T) {
	requireStress(t)
	runtime.GC()
	var baseline runtime.MemStats
	runtime.ReadMemStats(&baseline)
	var peakAlloc atomic.Uint64
	peakAlloc.Store(baseline.Alloc)
	stopMemorySample := make(chan struct{})
	memorySampleDone := make(chan struct{})
	go func() {
		defer close(memorySampleDone)
		ticker := time.NewTicker(5 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stopMemorySample:
				return
			case <-ticker.C:
				var current runtime.MemStats
				runtime.ReadMemStats(&current)
				for observed := peakAlloc.Load(); current.Alloc > observed && !peakAlloc.CompareAndSwap(observed, current.Alloc); observed = peakAlloc.Load() {
				}
			}
		}
	}()
	defer func() {
		close(stopMemorySample)
		<-memorySampleDone
	}()
	_, server := newTestHTTPServer(t, t.TempDir(), 80*1024*1024)
	const fileSize = int64(64 * 1024 * 1024)
	pipeReader, pipeWriter := io.Pipe()
	multipartWriter := multipart.NewWriter(pipeWriter)
	expectedDigest := make(chan []byte, 1)
	writeError := make(chan error, 1)
	go func() {
		hasher := sha256.New()
		if err := multipartWriter.WriteField("uid", "00112233445566778899aabbccddeeff"); err != nil {
			writeError <- err
			_ = pipeWriter.CloseWithError(err)
			return
		}
		if err := multipartWriter.WriteField("user", "large-file"); err != nil {
			writeError <- err
			_ = pipeWriter.CloseWithError(err)
			return
		}
		part, err := multipartWriter.CreateFormFile("file", "stream-64m.bin")
		if err == nil {
			_, err = io.CopyN(io.MultiWriter(part, hasher), &repeatingReader{pattern: []byte("MiniChat-stream-")}, fileSize)
		}
		if closeErr := multipartWriter.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			writeError <- err
			_ = pipeWriter.CloseWithError(err)
			return
		}
		expectedDigest <- hasher.Sum(nil)
		writeError <- pipeWriter.Close()
	}()

	request, err := http.NewRequest(http.MethodPost, server.URL+"/api/files", pipeReader)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", multipartWriter.FormDataContentType())
	start := time.Now()
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-writeError; err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusCreated {
		content, _ := io.ReadAll(response.Body)
		_ = response.Body.Close()
		t.Fatalf("large upload status %d: %s", response.StatusCode, content)
	}
	var message Message
	if err := json.NewDecoder(response.Body).Decode(&message); err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	wantDigest := <-expectedDigest
	if message.FileSize != fileSize || message.SHA256 != hex.EncodeToString(wantDigest) {
		t.Fatalf("large upload metadata mismatch: %#v", message)
	}

	download, err := http.Get(server.URL + message.FileURL)
	if err != nil {
		t.Fatal(err)
	}
	downloadHasher := sha256.New()
	downloaded, copyErr := io.Copy(downloadHasher, download.Body)
	_ = download.Body.Close()
	if copyErr != nil || downloaded != fileSize || !bytes.Equal(downloadHasher.Sum(nil), wantDigest) {
		t.Fatalf("large download verification failed: bytes=%d err=%v", downloaded, copyErr)
	}
	elapsed := time.Since(start)
	peakGrowthMiB := float64(peakAlloc.Load()-baseline.Alloc) / (1024 * 1024)
	t.Logf("large streaming file: 64 MiB upload + download verified in %v (%.1f MiB/s aggregate), peak live heap growth %.1f MiB", elapsed, 128/elapsed.Seconds(), peakGrowthMiB)
}
