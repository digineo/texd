package s3

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/digineo/texd/refstore"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testCredentials(t *testing.T) {
	t.Helper()
	t.Setenv("AWS_ACCESS_KEY_ID", "GK00000000000000000000000000000000")
	t.Setenv("AWS_SECRET_ACCESS_KEY", strings.Repeat("0", 64))
	t.Setenv("AWS_SESSION_TOKEN", "")
	t.Setenv("AWS_PROFILE", "")
	t.Setenv("AWS_DEFAULT_PROFILE", "")
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_CONFIG_FILE", os.DevNull)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", os.DevNull)
}

func testStore(t *testing.T, prefix string, handler http.HandlerFunc) refstore.Adapter {
	t.Helper()
	testCredentials(t)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	adapter, err := refstore.NewStore("s3://assets/"+prefix+"?region=garage&endpoint="+url.QueryEscape(server.URL), nil)
	require.NoError(t, err)
	return adapter
}

func TestNew(t *testing.T) {
	testCredentials(t)
	t.Setenv("AWS_REGION", "eu-west-1")
	adapter, err := refstore.NewStore("s3://assets", nil)
	require.NoError(t, err)
	s := adapter.(*store)
	assert.Equal(t, "texd/", s.prefix)
	assert.Equal(t, "eu-west-1", s.client.Options().Region)

	for _, dsn := range []string{
		"s3://", "s3://user:pass@assets", "s3://assets:3900", "s3://assets#other",
		"s3://assets?endpoint=", "s3://assets?endpoint=localhost:3900",
		"s3://assets?endpoint=https://user:pass@localhost", "s3://assets?endpoint=ftp://localhost",
		"s3://assets?region=one&region=two", "s3://assets?typo=region", "s3://assets?region=%xx",
		"s3://assets/" + strings.Repeat("x", 981),
	} {
		_, err := refstore.NewStore(dsn, nil)
		assert.Error(t, err, dsn)
	}

	_, err = refstore.NewStore("s3://assets", &refstore.PurgeOnStart{})
	require.ErrorContains(t, err, "configure retention on the bucket")
	policy, err := refstore.NewAccessList(10, 0)
	require.NoError(t, err)
	_, err = refstore.NewStore("s3://assets", policy)
	require.ErrorContains(t, err, "configure retention on the bucket")
}

func TestStoreAndCopyFile(t *testing.T) {
	input := []byte("shared\x00reference")
	id := refstore.NewIdentifier(input)
	a := testStore(t, "fonts/v1/", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/assets/fonts/v1/"+id.Raw(), r.URL.Path)
		assert.Contains(t, r.Header.Get("Authorization"), "/garage/s3/")
		switch r.Method {
		case http.MethodPut:
			body, err := io.ReadAll(r.Body)
			assert.NoError(t, err)
			assert.Equal(t, input, body)
		case http.MethodHead:
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			_, _ = w.Write(input)
		default:
			t.Errorf("unexpected method %s", r.Method)
		}
	})
	require.NoError(t, a.Store(nil, bytes.NewReader(input)))
	require.True(t, a.Exists(id))
	var dst bytes.Buffer
	require.NoError(t, a.CopyFile(nil, id, &dst))
	assert.Equal(t, input, dst.Bytes())
}

func TestMissingReference(t *testing.T) {
	id := refstore.NewIdentifier(nil)
	a := testStore(t, "", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/assets/texd/"+id.Raw(), r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, "<Error><Code>NoSuchKey</Code></Error>")
		} else {
			assert.Equal(t, http.MethodHead, r.Method)
		}
	})
	assert.False(t, a.Exists(id))
	assert.ErrorIs(t, a.CopyFile(nil, id, io.Discard), refstore.ErrUnknownReference)

	missingBucket := testStore(t, "", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, "<Error><Code>NoSuchBucket</Code></Error>")
	})
	assert.ErrorContains(t, missingBucket.CopyFile(nil, id, io.Discard), "NoSuchBucket")
}

func TestStorageErrors(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	a := testStore(t, "", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, "<Error><Code>AccessDenied</Code></Error>")
	})
	err := a.CopyFile(nil, refstore.NewIdentifier(nil), io.Discard)
	require.ErrorContains(t, err, "AccessDenied")
	assert.NotErrorIs(t, err, refstore.ErrUnknownReference)
	assert.ErrorContains(t, a.Store(nil, bytes.NewReader(nil)), "AccessDenied")
	assert.ErrorIs(t, a.Store(nil, iotest.ErrReader(io.ErrClosedPipe)), io.ErrClosedPipe)
	files, err := os.ReadDir(tmp)
	require.NoError(t, err)
	assert.Empty(t, files)

	r, w := io.Pipe()
	require.NoError(t, r.Close())
	defer func() { _ = w.Close() }()
	reader := testStore(t, "", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "data")
	})
	assert.ErrorIs(t, reader.CopyFile(nil, refstore.NewIdentifier([]byte("data")), w), io.ErrClosedPipe)
}

func TestGarage(t *testing.T) {
	if os.Getenv("TEXD_TEST_GARAGE") != "1" {
		t.Skip("see docs/contributing.md to run the local Garage test")
	}
	testCredentials(t)
	const dsn = "s3://assets/shared?region=garage&endpoint=http://127.0.0.1:3900"
	writer, err := refstore.NewStore(dsn, nil)
	require.NoError(t, err)
	reader, err := refstore.NewStore(dsn, nil)
	require.NoError(t, err)
	other, err := refstore.NewStore(strings.Replace(dsn, "/shared", "/other", 1), nil)
	require.NoError(t, err)
	for _, input := range [][]byte{[]byte("shared\x00reference"), nil} {
		id := refstore.NewIdentifier(input)
		require.NoError(t, writer.Store(nil, bytes.NewReader(input)))
		require.True(t, reader.Exists(id))
		var dst bytes.Buffer
		require.NoError(t, reader.CopyFile(nil, id, &dst))
		assert.Equal(t, string(input), dst.String())
		assert.False(t, other.Exists(id))
		assert.ErrorIs(t, other.CopyFile(nil, id, io.Discard), refstore.ErrUnknownReference)
	}
}
