package storage

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/google/uuid"
	"github.com/n-creativesystem/go-packages/lib/trace"
	"github.com/nonchan7720/manifold/pkg/util"
)

const defaultURLExpiration = 1 * time.Hour

type S3API interface {
	UploadObject(
		ctx context.Context,
		input *transfermanager.UploadObjectInput,
	) (*transfermanager.UploadObjectOutput, error)
	PresignGetObject(
		ctx context.Context,
		params *s3.GetObjectInput,
		expires time.Duration,
	) (string, error)
	AccessCheck(ctx context.Context, bucket string) error
	GetObject(
		ctx context.Context,
		params *s3.GetObjectInput,
		optFns ...func(*s3.Options),
	) (*s3.GetObjectOutput, error)
}

type s3Service struct {
	api       S3API
	bucket    string
	keyPrefix string
}

func NewS3Uploader(api S3API, bucketName, keyPrefix string) MediaService {
	return &s3Service{
		api:       api,
		bucket:    bucketName,
		keyPrefix: keyPrefix,
	}
}

func (u *s3Service) SaveContent(
	ctx context.Context,
	data []byte,
	contentType string,
) (_ string, _ string, rErr error) {
	// ID に拡張子を付ける。ID はオブジェクトキーとダウンロード URL の末尾、resource_link の
	// name にそのまま使われるので、受け手が拡張子からファイル種別を判断できるようになる。
	// DownloadContent は ID をそのままキーにするため、拡張子の無い既存オブジェクトも読める。
	id := uuid.Must(uuid.NewV7()).String() + extensionFor(contentType, data)

	bucket := aws.String(u.bucket)
	key := aws.String(fmt.Sprintf("%s/%s", u.keyPrefix, id))

	// ID を知っていれば /media/download/{id} から認証なしで取得できるので、スパンとエラー文に載せない。
	ctx = trace.StartSpan(ctx, "MediaService/S3/Upload")
	defer func() { trace.EndSpan(ctx, rErr) }()
	_, err := u.api.UploadObject(ctx, &transfermanager.UploadObjectInput{
		Bucket:      bucket,
		Key:         key,
		Body:        bytes.NewBuffer(data),
		ContentType: aws.String(contentType),
	})
	if err != nil {
		return "", "", fmt.Errorf("failed to s3 upload: %w", redactID(err, id))
	}
	url, err := u.api.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket: bucket,
		Key:    key,
	}, defaultURLExpiration)
	if err != nil {
		return "", "", fmt.Errorf("failed to generate pre-sign url: %w", redactID(err, id))
	}
	return id, url, nil
}

func (u *s3Service) DownloadContent(
	ctx context.Context,
	id string,
) (_ io.ReadCloser, _ string, rErr error) {
	bucket := aws.String(u.bucket)
	key := aws.String(fmt.Sprintf("%s/%s", u.keyPrefix, id))

	ctx = trace.StartSpan(ctx, "MediaService/S3/DownloadContent")
	defer func() { trace.EndSpan(ctx, rErr) }()

	resp, err := u.api.GetObject(ctx, &s3.GetObjectInput{
		Bucket: bucket,
		Key:    key,
	})
	if err != nil {
		return nil, "", fmt.Errorf("failed to get file content: %w", redactID(err, id))
	}
	return resp.Body, aws.ToString(resp.ContentType), nil
}

// redactID は、SDK のエラーの文言からファイルの ID を取り除く。接続の失敗では URL、権限の不足では
// ARN の形で、オブジェクトキーが文言に含まれる。
func redactID(err error, id string) error {
	// 直前の区切りも含めて探す。ダウンロードの ID はリクエストの値なので、短い文字列だと無関係な部分に
	// 一致する。
	return util.RedactError(err, "/"+id)
}

func (u *s3Service) AccessCheck(ctx context.Context) error {
	return u.api.AccessCheck(ctx, u.bucket)
}

func (u *s3Service) Enabled() bool { return true }
