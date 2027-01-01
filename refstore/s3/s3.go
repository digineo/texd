// Package s3 implements a reference store shared by texd instances using
// Amazon S3 or a compatible object store. Import it for its side effects
// to register the "s3://" adapter with refstore.
package s3

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
	"github.com/digineo/texd/refstore"
	"github.com/digineo/xlog"
)

const (
	operationTimeout = 30 * time.Second
	maxKeyBytes      = 1024
)

func init() {
	refstore.RegisterAdapter("s3", New)
}

type store struct {
	client *s3.Client
	bucket string
	prefix string
}

// New opens an existing bucket using the AWS SDK's default credential chain.
// The DSN is s3://bucket[/prefix][?region=...&endpoint=...]. The default
// prefix is "texd/". Custom endpoints use path-style addressing.
// Configure expiration on the bucket, since retention is shared by all nodes.
func New(dsn *url.URL, rp refstore.RetentionPolicy) (refstore.Adapter, error) {
	if _, ok := rp.(*refstore.KeepForever); rp != nil && !ok {
		return nil, errors.New("s3: use the keep policy and configure retention on the bucket")
	}
	if dsn.Host == "" || strings.Contains(dsn.Host, ":") || dsn.User != nil || dsn.Fragment != "" {
		return nil, errors.New("s3: expected s3://bucket[/prefix] without credentials")
	}
	q, err := url.ParseQuery(dsn.RawQuery)
	if err != nil {
		return nil, errors.New("s3: invalid query string")
	}
	for name, values := range q {
		if (name != "region" && name != "endpoint") || len(values) != 1 || values[0] == "" {
			return nil, fmt.Errorf("s3: invalid parameter %q", name)
		}
	}
	endpoint := q.Get("endpoint")
	if endpoint != "" {
		u, err := url.Parse(endpoint)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
			u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return nil, errors.New("s3: expected an HTTP(S) endpoint without credentials, query or fragment")
		}
	}

	prefix := strings.Trim(dsn.Path, "/")
	if prefix == "" {
		prefix = "texd"
	}
	if len(prefix)+1+len(refstore.NewIdentifier(nil).Raw()) > maxKeyBytes {
		return nil, errors.New("s3: prefix exceeds the object key size limit")
	}

	cfg, err := config.LoadDefaultConfig(context.Background(),
		config.WithRegion(q.Get("region")), config.WithDefaultRegion("us-east-1"))
	if err != nil {
		return nil, fmt.Errorf("s3: loading configuration: %w", err)
	}
	client := s3.NewFromConfig(cfg, func(o *s3.Options) {
		if endpoint != "" {
			o.BaseEndpoint = aws.String(endpoint)
		}
		o.UsePathStyle = o.BaseEndpoint != nil
	})
	return &store{client: client, bucket: dsn.Host, prefix: prefix + "/"}, nil
}

func (s *store) key(id refstore.Identifier) *string {
	return aws.String(s.prefix + id.Raw())
}

func (s *store) Store(_ xlog.Logger, r io.Reader) error {
	// The key depends on the entire contents. Spool non-seekable inputs to
	// disk so the SDK can rewind for signing and retries without a RAM copy.
	f, err := os.CreateTemp("", "texd-ref-*")
	if err != nil {
		return fmt.Errorf("s3: creating temporary file: %w", err)
	}
	defer func() {
		_ = f.Close()
		_ = os.Remove(f.Name())
	}()
	id, err := refstore.ReadIdentifier(io.TeeReader(r, f))
	if err != nil {
		return fmt.Errorf("s3: reading reference: %w", err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("s3: rewinding reference: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	_, err = s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: &s.bucket,
		Key:    s.key(id),
		Body:   f,
	})
	if err != nil {
		return fmt.Errorf("s3: storing reference: %w", err)
	}
	return nil
}

func (s *store) CopyFile(_ xlog.Logger, id refstore.Identifier, w io.Writer) error {
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	obj, err := s.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: &s.bucket,
		Key:    s.key(id),
	})
	if err != nil {
		var apiErr smithy.APIError
		if errors.As(err, &apiErr) && (apiErr.ErrorCode() == "NoSuchKey" || apiErr.ErrorCode() == "NotFound") {
			return refstore.ErrUnknownReference
		}
		return fmt.Errorf("s3: retrieving reference: %w", err)
	}
	defer func() { _ = obj.Body.Close() }()
	if _, err := io.Copy(w, obj.Body); err != nil {
		return fmt.Errorf("s3: copying reference: %w", err)
	}
	return nil
}

func (s *store) Exists(id refstore.Identifier) bool {
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	_, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: &s.bucket,
		Key:    s.key(id),
	})
	return err == nil
}
