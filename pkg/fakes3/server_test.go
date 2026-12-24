package fakes3_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/unedtamps/ticketbus/pkg/fakes3"
	"github.com/unedtamps/ticketbus/pkg/s3"
)

func TestFakeS3_WorksWithRealS3Client(t *testing.T) {
	fake := fakes3.NewServer()
	srv := httptest.NewServer(fake.Handler())
	defer srv.Close()

	client, err := s3.New(s3.Config{
		Endpoint:  strings.TrimPrefix(srv.URL, "http://"),
		Secure:    false,
		Region:    "auto",
		AccessKey: "test-key",
		SecretKey: "test-secret",
		Bucket:    "ticketbus-test",
		PublicURL: srv.URL + "/ticketbus-test",
	})
	require.NoError(t, err)

	payload := []byte("\x89PNG\r\n\x1a\nfake-png-bytes")
	key := "payout-evidence/evt-1/att-1/proof.png"

	err = client.Upload(context.Background(), key, bytes.NewReader(payload), int64(len(payload)), "image/png")
	require.NoError(t, err)
	assert.Equal(t, 1, fake.Count())

	// Public URL download returns exact bytes and content type.
	resp, err := http.Get(client.PublicURL(key))
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "image/png", resp.Header.Get("Content-Type"))
	assert.NotEmpty(t, resp.Header.Get("ETag"))

	got, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Equal(t, payload, got)

	// In-memory inspection helper matches.
	obj, ok := fake.Get("ticketbus-test/" + key)
	require.True(t, ok)
	assert.Equal(t, payload, obj.Body)
	assert.Equal(t, "image/png", obj.ContentType)
}

func TestFakeS3_HealthHeadDeleteAndNotFound(t *testing.T) {
	fake := fakes3.NewServer()
	srv := httptest.NewServer(fake.Handler())
	defer srv.Close()

	// Health endpoint.
	resp, err := http.Get(srv.URL + "/health")
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	// Missing object -> 404.
	resp, err = http.Get(srv.URL + "/bucket/missing.png")
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)

	// Put, Head, Delete, then 404.
	req, err := http.NewRequest(http.MethodPut, srv.URL+"/bucket/a/b.txt", strings.NewReader("hello"))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "text/plain")
	resp, err = http.DefaultClient.Do(req)
	require.NoError(t, err)
	_ = resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	resp, err = http.Head(srv.URL + "/bucket/a/b.txt")
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "text/plain", resp.Header.Get("Content-Type"))

	delReq, err := http.NewRequest(http.MethodDelete, srv.URL+"/bucket/a/b.txt", nil)
	require.NoError(t, err)
	resp, err = http.DefaultClient.Do(delReq)
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusNoContent, resp.StatusCode)
	assert.Equal(t, 0, fake.Count())

	resp, err = http.Head(srv.URL + "/bucket/a/b.txt")
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}
