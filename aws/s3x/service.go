package s3x

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// Service is simple abstraction layer to work with a S3-compatible storage service
type Service struct {
	Client *s3.Client

	// Region is the AWS region resolved from the SDK default chain, and is what object URLs are qualified with when
	// using virtual-host style URLs. It can be empty when using path-style URLs.
	Region string

	urler ObjectURLer
}

// NewService creates a new S3 service, resolving credentials and region from the standard AWS SDK default chain. A
// resolvable region is required for virtual-host style object URLs.
func NewService(ctx context.Context, endpoint string, pathStyle bool) (*Service, error) {
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return nil, err
	}

	var urler ObjectURLer
	if pathStyle {
		urler = PathStyleURLer(endpoint)
	} else {
		if cfg.Region == "" {
			return nil, errors.New("unable to resolve AWS region, required for virtual-host style object URLs")
		}
		urler = VirtualHostURLer(cfg.Region)
	}

	client := s3.NewFromConfig(cfg, func(o *s3.Options) {
		if endpoint != "" {
			o.BaseEndpoint = aws.String(endpoint)
		}

		o.UsePathStyle = pathStyle // urls as endpoint/bucket/key instead of bucket.endpoint/key
	})

	return &Service{Client: client, Region: cfg.Region, urler: urler}, nil
}

// ObjectURL returns the publicly accessible URL for the given object
func (s *Service) ObjectURL(bucket, key string) string {
	return s.urler(bucket, key)
}

// Test is a convenience method to HEAD a bucket to test if it exists and we can access it
func (s *Service) Test(ctx context.Context, bucket string) error {
	_, err := s.Client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String(bucket)})
	return err
}

// GetObject is a convenience method to get an object from S3 and read its contents into a byte slice
func (s *Service) GetObject(ctx context.Context, bucket, key string) (string, []byte, error) {
	out, err := s.Client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return "", nil, fmt.Errorf("error getting S3 object: %w", err)
	}
	defer out.Body.Close()

	body, err := io.ReadAll(out.Body)
	if err != nil {
		return "", nil, fmt.Errorf("error reading S3 object: %w", err)
	}

	return aws.ToString(out.ContentType), body, nil
}

// PutObject is a convenience method to put the given object and return its publicly accessible URL
func (s *Service) PutObject(ctx context.Context, bucket, key string, contentType string, body []byte, acl types.ObjectCannedACL) (string, error) {
	if err := s.put(ctx, bucket, key, contentType, body, acl); err != nil {
		return "", fmt.Errorf("error putting S3 object: %w", err)
	}
	return s.urler(bucket, key), nil
}

func (s *Service) put(ctx context.Context, bucket, key string, contentType string, body []byte, acl types.ObjectCannedACL) error {
	_, err := s.Client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:      aws.String(bucket),
		Body:        bytes.NewReader(body),
		Key:         aws.String(key),
		ContentType: aws.String(contentType),
		ACL:         acl,
	})
	return err
}

// Upload is our type for a file in a batch upload
type Upload struct {
	Bucket      string
	Key         string
	ContentType string
	Body        []byte
	ACL         types.ObjectCannedACL

	// set by BatchPut
	URL   string
	Error error
}

// BatchPut writes the entire batch of items to the passed in URLs, returning a map of errors if any.
// Writes will be retried up to three times automatically.
func (s *Service) BatchPut(ctx context.Context, us []*Upload, workers int) error {
	uploads := make(chan *Upload, len(us))
	errs := make(chan error, len(us))
	stop := make(chan bool)
	wg := &sync.WaitGroup{}

	// start our workers
	for range workers {
		wg.Go(func() { s.batchWorker(ctx, uploads, errs, stop) })
	}

	// add all our uploads to our work queue
	for _, u := range us {
		uploads <- u
	}

	// read all our errors out, we'll stop everything if we encounter one
	var err error
	for range len(us) {
		if e := <-errs; e != nil {
			err = e
			break
		}
	}

	// stop everyone
	close(stop)

	// wait for everything to finish up
	wg.Wait()

	return err
}

func (s *Service) batchWorker(ctx context.Context, uploads chan *Upload, errs chan error, stop chan bool) {
	for {
		select {
		case u := <-uploads:
			var err error
			for range 3 {
				// we use a short timeout per request, better to retry than wait on a stalled connection and waste all our time
				// TODO: validate choice of 15 seconds against real world performance
				uctx, cancel := context.WithTimeout(ctx, time.Second*15)
				err = s.put(uctx, u.Bucket, u.Key, u.ContentType, u.Body, u.ACL)
				cancel()

				if err == nil {
					break
				}
			}

			if err == nil {
				u.URL = s.urler(u.Bucket, u.Key)
			} else {
				u.Error = err
			}

			errs <- err

		case <-stop:
			return
		}
	}
}

// EmptyBucket is a convenience method to delete all the objects in a bucket
func (s *Service) EmptyBucket(ctx context.Context, bucket string) error {
	request := &s3.ListObjectsV2Input{Bucket: aws.String(bucket)}

	for {
		response, err := s.Client.ListObjectsV2(ctx, request)
		if err != nil {
			return fmt.Errorf("error listing S3 objects: %w", err)
		}

		if len(response.Contents) > 0 {
			del := &types.Delete{}

			for _, obj := range response.Contents {
				del.Objects = append(del.Objects, types.ObjectIdentifier{Key: obj.Key})
			}

			_, err = s.Client.DeleteObjects(ctx, &s3.DeleteObjectsInput{Bucket: aws.String(bucket), Delete: del})
			if err != nil {
				return fmt.Errorf("error deleting S3 objects: %w", err)
			}
		}

		request.ContinuationToken = response.NextContinuationToken

		if !aws.ToBool(response.IsTruncated) {
			break
		}
	}

	return nil
}
