package s3fake_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/orbelle/satelle/v2/blobstore/s3store/s3fake"
)

func status(err error) int {
	var r interface{ HTTPStatusCode() int }
	if errors.As(err, &r) {
		return r.HTTPStatusCode()
	}
	return 0
}

func TestFakeAnswersAsABucketDoes_AC9(t *testing.T) {
	ctx := context.Background()
	f := s3fake.New()
	key := aws.String("sha256/ab/ab")
	if _, err := f.HeadObject(ctx, &s3.HeadObjectInput{Key: key}); status(err) != http.StatusNotFound {
		t.Fatalf("head of a missing key: %v", err)
	}
	if _, err := f.GetObject(ctx, &s3.GetObjectInput{Key: key}); status(err) != http.StatusNotFound {
		t.Fatalf("get of a missing key: %v", err)
	}
	put := func(body string) error {
		_, err := f.PutObject(ctx, &s3.PutObjectInput{Key: key, Body: strings.NewReader(body), ContentLength: aws.Int64(int64(len(body))), IfNoneMatch: aws.String("*")})
		return err
	}
	if err := put("first"); err != nil {
		t.Fatal(err)
	}
	if err := put("second"); status(err) != http.StatusPreconditionFailed {
		t.Fatalf("If-None-Match on an existing key: %v", err)
	}
	if b, ok := f.Object(*key); !ok || string(b) != "first" || f.Count() != 1 {
		t.Fatalf("object %q %v, count %d", b, ok, f.Count())
	}
	f.Break(errors.New("connection refused"))
	if _, err := f.HeadObject(ctx, &s3.HeadObjectInput{Key: key}); err == nil || status(err) != 0 {
		t.Fatalf("head through a broken transport: %v", err)
	}
}
