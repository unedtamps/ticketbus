// Package fakes3 is a lightweight, in-memory S3-compatible HTTP server for
// integration and E2E tests. It speaks the subset of the S3 HTTP API that
// pkg/s3 (minio-go) and browser image downloads use:
//
//   - GET  /health               — liveness probe for Docker Compose
//   - PUT  /{bucket}/{key...}    — PutObject (stores body, Content-Type, MD5 ETag)
//   - GET  /{bucket}/{key...}    — GetObject (or GetBucketLocation when ?location)
//   - HEAD /{bucket}/{key...}    — HeadObject / HeadBucket
//   - DELETE /{bucket}/{key...}  — DeleteObject
//
// Using fake-s3 lets both integration and E2E tests exercise the real pkg/s3
// client (including SigV4 request signing) without MinIO, R2 credentials, or
// local-filesystem fallbacks inside production services.
package fakes3

import (
	"bufio"
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// Object is one stored S3 object.
type Object struct {
	Body        []byte
	ContentType string
	ETag        string
}

// Server holds in-memory S3 objects behind an HTTP handler.
type Server struct {
	mu      sync.RWMutex
	objects map[string]Object // key: "{bucket}/{objectKey}"
}

// NewServer creates an empty in-memory S3 server.
func NewServer() *Server {
	return &Server{
		objects: make(map[string]Object),
	}
}

// Handler returns the http.Handler serving S3 requests and /health.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(s.serveHTTP)
}

func (s *Server) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/health" && r.Method == http.MethodGet {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"status":  "ok",
			"service": "fake-s3",
		})
		return
	}

	fullKey := strings.TrimPrefix(r.URL.Path, "/")
	if fullKey == "" {
		w.WriteHeader(http.StatusOK)
		return
	}

	// Bucket-level requests have no "/" after the bucket name (e.g.
	// GET /{bucket}?location or HEAD /{bucket}).
	if !strings.Contains(fullKey, "/") {
		s.handleBucket(w, r)
		return
	}

	switch r.Method {
	case http.MethodPut:
		s.handlePut(w, r, fullKey)
	case http.MethodGet:
		s.handleGet(w, r, fullKey)
	case http.MethodHead:
		s.handleHead(w, fullKey)
	case http.MethodDelete:
		s.handleDelete(w, fullKey)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleBucket(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && r.URL.Query().Has("location") {
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><LocationConstraint xmlns="http://s3.amazonaws.com/doc/2006-03-01/">auto</LocationConstraint>`))
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) handlePut(w http.ResponseWriter, r *http.Request, fullKey string) {
	body, err := readS3Body(r)
	if err != nil {
		http.Error(w, "read body failed", http.StatusBadRequest)
		return
	}
	sum := md5.Sum(body)
	etag := fmt.Sprintf("%q", hex.EncodeToString(sum[:]))
	contentType := r.Header.Get("Content-Type")
	if contentType == "" {
		contentType = http.DetectContentType(body)
	}

	s.mu.Lock()
	s.objects[fullKey] = Object{
		Body:        body,
		ContentType: contentType,
		ETag:        etag,
	}
	s.mu.Unlock()

	w.Header().Set("ETag", etag)
	w.WriteHeader(http.StatusOK)
}

// readS3Body reads a PutObject request body, unwrapping AWS SigV4 streaming
// chunked framing (STREAMING-AWS4-HMAC-SHA256-PAYLOAD / aws-chunked) that
// minio-go uses by default so stored objects contain the exact raw file bytes.
func readS3Body(r *http.Request) ([]byte, error) {
	sha := r.Header.Get("X-Amz-Content-Sha256")
	enc := r.Header.Get("Content-Encoding")
	if !strings.HasPrefix(sha, "STREAMING-") && !strings.Contains(enc, "aws-chunked") {
		return io.ReadAll(r.Body)
	}

	br := bufio.NewReader(r.Body)
	var out bytes.Buffer
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			if err == io.EOF && line == "" {
				break
			}
			return nil, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			continue
		}
		sizeHex := line
		if idx := strings.IndexByte(line, ';'); idx >= 0 {
			sizeHex = line[:idx]
		}
		n, err := strconv.ParseInt(strings.TrimSpace(sizeHex), 16, 64)
		if err != nil || n < 0 {
			return nil, fmt.Errorf("invalid aws-chunked size %q", sizeHex)
		}
		if n == 0 {
			break
		}
		if _, err := io.CopyN(&out, br, n); err != nil {
			return nil, err
		}
		// Consume the CRLF terminating the chunk payload.
		if _, err := br.ReadString('\n'); err != nil && err != io.EOF {
			return nil, err
		}
	}
	return out.Bytes(), nil
}

func (s *Server) handleGet(w http.ResponseWriter, _ *http.Request, fullKey string) {
	s.mu.RLock()
	obj, ok := s.objects[fullKey]
	s.mu.RUnlock()
	if !ok {
		http.NotFound(w, &http.Request{})
		return
	}
	w.Header().Set("Content-Type", obj.ContentType)
	w.Header().Set("ETag", obj.ETag)
	w.Header().Set("Content-Length", strconv.Itoa(len(obj.Body)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(obj.Body)
}

func (s *Server) handleHead(w http.ResponseWriter, fullKey string) {
	s.mu.RLock()
	obj, ok := s.objects[fullKey]
	s.mu.RUnlock()
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", obj.ContentType)
	w.Header().Set("ETag", obj.ETag)
	w.Header().Set("Content-Length", strconv.Itoa(len(obj.Body)))
	w.WriteHeader(http.StatusOK)
}

func (s *Server) handleDelete(w http.ResponseWriter, fullKey string) {
	s.mu.Lock()
	delete(s.objects, fullKey)
	s.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

// Get returns a copy of the stored object for "{bucket}/{key}" (or a raw path
// key when key is empty).
func (s *Server) Get(fullKey string) (Object, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	obj, ok := s.objects[strings.TrimPrefix(fullKey, "/")]
	if !ok {
		return Object{}, false
	}
	body := make([]byte, len(obj.Body))
	copy(body, obj.Body)
	obj.Body = body
	return obj, true
}

// Count returns how many objects are currently stored.
func (s *Server) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.objects)
}

// Reset removes all stored objects.
func (s *Server) Reset() {
	s.mu.Lock()
	s.objects = make(map[string]Object)
	s.mu.Unlock()
}
