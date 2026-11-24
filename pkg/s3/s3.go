package s3

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

func GetObject(ctx context.Context, key string) (*s3.GetObjectOutput, error) {
	awsConfig, configErr := getAWSConfig(ctx)
	if configErr != nil {
		return nil, fmt.Errorf("failed to create AWS session | pkg/s3/s3.go#GetObject: %w", configErr)
	}

	s3Client := s3.NewFromConfig(awsConfig)

	result, getErr := s3Client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(os.Getenv("S3_BUCKET")),
		Key:    aws.String(key),
	})

	if getErr != nil {
		return nil, fmt.Errorf("failed to get object | pkg/s3/s3.go#GetObject: %w", getErr)
	}

	return result, nil
}

func PutObject(ctx context.Context, key string, body io.ReadSeeker) (*s3.PutObjectOutput, error) {
	awsConfig, configErr := getAWSConfig(ctx)
	if configErr != nil {
		return nil, fmt.Errorf("failed to create AWS session | pkg/s3/s3.go#PutObject: %w", configErr)
	}

	s3Client := s3.NewFromConfig(awsConfig)

	result, putErr := s3Client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(os.Getenv("S3_BUCKET")),
		Key:    aws.String(key),
		Body:   body,
	})

	if putErr != nil {
		return nil, fmt.Errorf("failed to put object | pkg/s3/s3.go#PutObject: %w", putErr)
	}

	return result, nil
}

func getAWSConfig(ctx context.Context) (aws.Config, error) {
	cfg, cfgErr := config.LoadDefaultConfig(ctx,
		config.WithRegion("us-east-1"),
	)

	if cfgErr != nil {
		return cfg, fmt.Errorf("failed to load AWS config: %w", cfgErr)
	}

	if os.Getenv("RUN_ENV") != "PRODUCTION" {
		cfg.Credentials = aws.NewCredentialsCache(credentials.NewStaticCredentialsProvider(
			os.Getenv("AWS_ACCESS_KEY_ID"),
			os.Getenv("AWS_SECRET_ACCESS_KEY"),
			"",
		))
	}

	return cfg, nil
}
