package routes

import (
	"context"
	"io"
	"sync"

	"go.mongodb.org/mongo-driver/v2/mongo"
)

// downloadStreamWithCancel releases both the GridFS cursor and its database
// timeout context when fasthttp finishes or aborts streaming the response.
type downloadStreamWithCancel struct {
	*mongo.GridFSDownloadStream
	cancel context.CancelFunc
	once   sync.Once
}

func (stream *downloadStreamWithCancel) Read(buffer []byte) (int, error) {
	n, err := stream.GridFSDownloadStream.Read(buffer)
	if err != nil {
		_ = stream.Close()
	}
	return n, err
}

func (stream *downloadStreamWithCancel) Close() error {
	var closeErr error
	stream.once.Do(func() {
		closeErr = stream.GridFSDownloadStream.Close()
		stream.cancel()
	})
	return closeErr
}

var _ io.ReadCloser = (*downloadStreamWithCancel)(nil)
