package s3store

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"

	"github.com/orbelle/satelle/v2/blobstore"
)

type Client interface {
	PutObject(ctx context.Context, in *s3.PutObjectInput, opts ...func(*s3.Options)) (*s3.PutObjectOutput, error)
	GetObject(ctx context.Context, in *s3.GetObjectInput, opts ...func(*s3.Options)) (*s3.GetObjectOutput, error)
	HeadObject(ctx context.Context, in *s3.HeadObjectInput, opts ...func(*s3.Options)) (*s3.HeadObjectOutput, error)
}

type Store struct {
	Client Client
	Bucket string
	Prefix string
	Spool  string
}

type Config struct {
	Bucket   string
	Endpoint string
	Region   string
	Prefix   string
	Spool    string
}

func New(ctx context.Context, cfg Config) (*Store, error) {
	if cfg.Bucket == "" {
		return nil, errors.New("blob store: no bucket")
	}
	var opts []func(*awsconfig.LoadOptions) error
	if cfg.Region != "" {
		opts = append(opts, awsconfig.WithRegion(cfg.Region))
	}
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("blob store: %w", err)
	}
	if awsCfg.Region == "" {
		awsCfg.Region = "auto"
	}
	client := s3.NewFromConfig(awsCfg, func(o *s3.Options) {
		o.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
		o.ResponseChecksumValidation = aws.ResponseChecksumValidationWhenRequired
		if cfg.Endpoint != "" {
			o.BaseEndpoint = aws.String(cfg.Endpoint)
			o.UsePathStyle = true
		}
	})
	return &Store{Client: client, Bucket: cfg.Bucket, Prefix: cfg.Prefix, Spool: cfg.Spool}, nil
}

func (s *Store) key(digest string) string {
	if s.Prefix != "" {
		return s.Prefix + "/" + blobstore.Key(digest)
	}
	return blobstore.Key(digest)
}

func (s *Store) Put(ctx context.Context, body io.Reader, want string) (blobstore.Blob, error) {
	sp, err := blobstore.Spool(s.Spool, body, want, blobstore.MaxSize)
	if err != nil {
		return blobstore.Blob{}, err
	}
	defer sp.Discard()
	_, err = s.Client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:        aws.String(s.Bucket),
		Key:           aws.String(s.key(sp.Digest)),
		Body:          sp.File,
		ContentLength: aws.Int64(sp.Size),
		ContentType:   aws.String("application/octet-stream"),
		IfNoneMatch:   aws.String("*"),
	})
	if err != nil && status(err) != http.StatusPreconditionFailed {
		return blobstore.Blob{}, fmt.Errorf("put blob %s: %w: %w", sp.Digest, blobstore.ErrUnavailable, err)
	}
	return sp.Blob, nil
}

func (s *Store) Open(ctx context.Context, digest string) (io.ReadCloser, error) {
	if !blobstore.Valid(digest) {
		return nil, blobstore.ErrInvalid
	}
	out, err := s.Client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(s.Bucket), Key: aws.String(s.key(digest))})
	if status(err) == http.StatusNotFound {
		return nil, blobstore.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("open blob %s: %w: %w", digest, blobstore.ErrUnavailable, err)
	}
	return out.Body, nil
}

func (s *Store) Has(ctx context.Context, digest string) (bool, error) {
	if !blobstore.Valid(digest) {
		return false, blobstore.ErrInvalid
	}
	_, err := s.Client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(s.Bucket), Key: aws.String(s.key(digest))})
	if status(err) == http.StatusNotFound {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("look up blob %s: %w: %w", digest, blobstore.ErrUnavailable, err)
	}
	return true, nil
}

func (s *Store) Probe(ctx context.Context) error {
	out, err := s.Client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(s.Bucket), Key: aws.String(s.key(blobstore.Digest(nil)))})
	var missing *types.NoSuchKey
	switch {
	case err == nil:
		return out.Body.Close()
	case errors.As(err, &missing):
		return nil
	default:
		return fmt.Errorf("read the bucket: %w: %w", blobstore.ErrUnavailable, err)
	}
}

func status(err error) int {
	var r interface{ HTTPStatusCode() int }
	if errors.As(err, &r) {
		return r.HTTPStatusCode()
	}
	return 0
}
