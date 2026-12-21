package s3store_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/orbelle/satelle/v2/blobstore"
	"github.com/orbelle/satelle/v2/blobstore/s3store"
	"github.com/orbelle/satelle/v2/blobstore/s3store/s3fake"
	"github.com/orbelle/satelle/v2/blobstore/storetest"
)

func TestFakeS3Contract_AC1_AC9(t *testing.T) {
	storetest.Run(t, func(t *testing.T) storetest.Subject {
		f := s3fake.New()
		broken := s3fake.New()
		broken.Fail = errors.New("dial tcp: connection refused")
		return storetest.Subject{
			Store:   &s3store.Store{Client: f, Bucket: "b", Spool: t.TempDir()},
			Broken:  &s3store.Store{Client: broken, Bucket: "b", Spool: t.TempDir()},
			Objects: func(*testing.T) int { return f.Count() },
		}
	})
}

func TestPutUsesTheContentAddressAndIfNoneMatch_AC1_AC2(t *testing.T) {
	f := s3fake.New()
	s := &s3store.Store{Client: f, Bucket: "b", Prefix: "factory", Spool: t.TempDir()}
	data := []byte("evidence")
	sum := blobstore.Digest(data)
	h := blobstore.Hex(sum)
	f.Objects["factory/sha256/"+h[:2]+"/"+h] = data
	if b, err := s.Put(context.Background(), bytes.NewReader(data), sum); err != nil || b.Digest != sum {
		t.Fatalf("AC2: an object already there is accepted as the same bytes: %+v %v", b, err)
	}
	if len(f.Puts) != 1 || f.Puts[0] != "factory/sha256/"+h[:2]+"/"+h {
		t.Fatalf("AC1: puts %v", f.Puts)
	}
	if _, err := s.Put(context.Background(), strings.NewReader("other"), sum); !errors.Is(err, blobstore.ErrMismatch) || len(f.Puts) != 1 {
		t.Fatalf("AC2: a mismatch reaches the bucket: %v, puts %v", err, f.Puts)
	}
	if _, err := s.Put(context.Background(), bytes.NewReader(make([]byte, blobstore.MaxSize+1)), ""); !errors.Is(err, blobstore.ErrTooLarge) || len(f.Puts) != 1 {
		t.Fatalf("AC6: an oversized body reaches the bucket: %v, puts %v", err, f.Puts)
	}
}

func TestPutAnswersOtherStatusesAsErrors_AC7(t *testing.T) {
	f := s3fake.New()
	f.Fail = s3fake.Status(http.StatusServiceUnavailable)
	s := &s3store.Store{Client: f, Bucket: "b", Spool: t.TempDir()}
	if _, err := s.Put(context.Background(), strings.NewReader("x"), ""); !errors.Is(err, blobstore.ErrUnavailable) {
		t.Fatalf("AC7: a 503 from the bucket was not taken as unavailable: %v", err)
	}
	if ok, err := s.Has(context.Background(), blobstore.Digest([]byte("x"))); ok || !errors.Is(err, blobstore.ErrUnavailable) {
		t.Fatalf("AC7: a 503 from the bucket was taken as an answer: %v %v", ok, err)
	}
	if _, err := s.Open(context.Background(), blobstore.Digest([]byte("x"))); !errors.Is(err, blobstore.ErrUnavailable) {
		t.Fatalf("AC7: a 503 from the bucket was not taken as unavailable on open: %v", err)
	}
}

const s3Image = "ghcr.io/orbelle/seaweedfs:latest@sha256:f26673b1a6c7545d8b68f70513ebe07b71d2c5d1173357039e5b679bcb5ea168"

func TestS3ContainerContract_AC1_AC9(t *testing.T) {
	endpoint, user, password, ok := s3Server(t)
	if !ok {
		t.Logf("AC9: no S3-compatible store: set SATELLE_TEST_S3_ENDPOINT, or pull %s for docker; the fake client ran the contract", s3Image)
		return
	}
	ctx := context.Background()
	client := s3Client(endpoint, user, password)
	bucket := "satelle-test"
	if _, err := client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String(bucket)}); err != nil && !strings.Contains(err.Error(), "BucketAlreadyOwnedByYou") {
		t.Fatalf("create bucket: %v", err)
	}
	storetest.Run(t, func(t *testing.T) storetest.Subject {
		prefix := random(t)
		return storetest.Subject{
			Store:  &s3store.Store{Client: client, Bucket: bucket, Prefix: prefix, Spool: t.TempDir()},
			Broken: &s3store.Store{Client: s3Client("http://127.0.0.1:1", user, password), Bucket: bucket, Prefix: prefix, Spool: t.TempDir()},
			Objects: func(t *testing.T) int {
				out, err := client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(bucket), Prefix: aws.String(prefix + "/")})
				if err != nil {
					t.Fatal(err)
				}
				return len(out.Contents)
			},
		}
	})
}

func s3Client(endpoint, user, password string) *s3.Client {
	return s3.New(s3.Options{
		Region:                     "auto",
		BaseEndpoint:               aws.String(endpoint),
		UsePathStyle:               true,
		Credentials:                credentials.NewStaticCredentialsProvider(user, password, ""),
		Retryer:                    aws.NopRetryer{},
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
		ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired,
	})
}

func random(t *testing.T) string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b[:])
}

func s3Server(t *testing.T) (endpoint, user, password string, ok bool) {
	if e := os.Getenv("SATELLE_TEST_S3_ENDPOINT"); e != "" {
		return e, os.Getenv("AWS_ACCESS_KEY_ID"), os.Getenv("AWS_SECRET_ACCESS_KEY"), true
	}
	if _, err := exec.LookPath("docker"); err != nil {
		return "", "", "", false
	}
	if exec.Command("docker", "image", "inspect", s3Image).Run() != nil {
		return "", "", "", false
	}
	user, password = "satelle", random(t)
	out, err := exec.Command("docker", "run", "-d", "--rm", "--label", "satelle-test-s3=1",
		"-p", "127.0.0.1::8333", s3Image, "server", "-s3", "-filer", "-dir=/data").Output()
	if err != nil {
		t.Fatalf("docker run %s: %v", s3Image, err)
	}
	id := strings.TrimSpace(string(out))
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", "-v", id).Run() })
	out, err = exec.Command("docker", "port", id, "8333/tcp").Output()
	if err != nil {
		t.Fatalf("docker port: %v", err)
	}
	hostPort, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	endpoint = "http://" + strings.TrimSpace(hostPort)
	client := s3Client(endpoint, user, password)
	deadline := time.Now().Add(90 * time.Second)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_, err := client.ListBuckets(ctx, &s3.ListBucketsInput{})
		cancel()
		if err == nil {
			return endpoint, user, password, true
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s did not answer: %v", s3Image, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestAC1ProbeTellsAMissingBucketFromAMissingKey(t *testing.T) {
	ctx := context.Background()
	f := s3fake.New()
	s := &s3store.Store{Client: f, Bucket: "b", Spool: t.TempDir()}
	if err := s.Probe(ctx); err != nil {
		t.Fatalf("AC1: a bucket without the probe key: %v", err)
	}
	if _, err := s.Put(ctx, bytes.NewReader(nil), ""); err != nil {
		t.Fatal(err)
	}
	if err := s.Probe(ctx); err != nil {
		t.Fatalf("AC1: a bucket holding the probe key: %v", err)
	}
	f.RemoveBucket(true)
	if has, err := s.Has(ctx, blobstore.Digest(nil)); err != nil || has {
		t.Fatalf("a HEAD cannot tell a missing bucket from a missing key, yet Has answered %v %v", has, err)
	}
	if err := s.Probe(ctx); !errors.Is(err, blobstore.ErrUnavailable) {
		t.Fatalf("AC1: a missing bucket probes as %v", err)
	}
	f.RemoveBucket(false)
	f.Break(errors.New("dial tcp: connection refused"))
	if err := s.Probe(ctx); !errors.Is(err, blobstore.ErrUnavailable) {
		t.Fatalf("AC1: a broken transport probes as %v", err)
	}
}
