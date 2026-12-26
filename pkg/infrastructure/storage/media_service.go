package storage

import (
	"context"
	"io"
	"net/url"
)

type MediaService interface {
	SaveContent(
		ctx context.Context,
		data []byte,
		contentType string,
	) (id string, url string, _ error)
	DownloadContent(ctx context.Context, id string) (io.ReadCloser, string, error)
	AccessCheck(ctx context.Context) error
	Enabled() bool
}

type ContentManagementService struct {
	MediaService

	hostURL *url.URL
}

func NewContentManagementService(hostURL *url.URL, service MediaService) *ContentManagementService {
	return &ContentManagementService{
		MediaService: service,
		hostURL:      hostURL,
	}
}

func (u *ContentManagementService) SaveContent(
	ctx context.Context,
	data []byte,
	contentType string,
) (id string, mediaURL string, _ error) {
	id, mediaURL, err := u.MediaService.SaveContent(ctx, data, contentType)
	if err != nil {
		return "", "", err
	}
	if u.hostURL == nil {
		return id, mediaURL, nil
	}
	respURL := u.hostURL.JoinPath(url.PathEscape(id))
	return id, respURL.String(), nil
}
