package s3fake

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"
)

type Fake struct {
	mu      sync.Mutex
	Objects map[string][]byte
	Puts    []string
	Fail    error
	gone    bool
}

func New() *Fake { return &Fake{Objects: map[string][]byte{}} }

func Status(code int) error {
	return StatusOf(code, fmt.Errorf("status %d", code))
}

func StatusOf(code int, err error) error {
	return &awshttp.ResponseError{ResponseError: &smithyhttp.ResponseError{
		Response: &smithyhttp.Response{Response: &http.Response{StatusCode: code}},
		Err:      err,
	}}
}

func noSuchBucket() error {
	return StatusOf(http.StatusNotFound, &smithy.GenericAPIError{Code: "NoSuchBucket", Message: "The specified bucket does not exist"})
}

func (f *Fake) PutObject(_ context.Context, in *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	if err := f.failure(); err != nil {
		return nil, err
	}
	body, err := io.ReadAll(in.Body)
	if err != nil {
		return nil, err
	}
	if in.ContentLength == nil || *in.ContentLength != int64(len(body)) {
		return nil, errors.New("content length does not match the body")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.gone {
		return nil, noSuchBucket()
	}
	key := *in.Key
	f.Puts = append(f.Puts, key)
	if _, ok := f.Objects[key]; ok && aws.ToString(in.IfNoneMatch) == "*" {
		return nil, Status(http.StatusPreconditionFailed)
	}
	f.Objects[key] = body
	return &s3.PutObjectOutput{}, nil
}

func (f *Fake) GetObject(_ context.Context, in *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	if err := f.failure(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.gone {
		return nil, noSuchBucket()
	}
	b, ok := f.Objects[*in.Key]
	if !ok {
		return nil, StatusOf(http.StatusNotFound, &types.NoSuchKey{Message: aws.String("The specified key does not exist.")})
	}
	return &s3.GetObjectOutput{Body: io.NopCloser(bytes.NewReader(b))}, nil
}

func (f *Fake) HeadObject(_ context.Context, in *s3.HeadObjectInput, _ ...func(*s3.Options)) (*s3.HeadObjectOutput, error) {
	if err := f.failure(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.Objects[*in.Key]; !ok || f.gone {
		return nil, Status(http.StatusNotFound)
	}
	return &s3.HeadObjectOutput{}, nil
}

func (f *Fake) Break(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Fail = err
}

func (f *Fake) RemoveBucket(gone bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gone = gone
}

func (f *Fake) failure() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Fail
}

func (f *Fake) Object(key string) ([]byte, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.Objects[key]
	return b, ok
}

func (f *Fake) Count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.Objects)
}
