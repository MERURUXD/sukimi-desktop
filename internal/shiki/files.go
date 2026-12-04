package shiki

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Fetch 取服务端给的文件路径（封面、页图、图标）。只认本服务端的路径，令牌不会发到别的主机。
func (s *Session) Fetch(ctx context.Context, path string) ([]byte, error) {
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		return nil, backend.ErrInvalidFilePath
	}
	return call(ctx, s, func(c *client.Client) ([]byte, error) {
		res, err := c.Open(ctx, path, "")
		var ce *client.Error
		if errors.As(err, &ce) && ce.Code != api.CodeUnauthorized {
			return nil, &backend.FileStatusError{Path: path, Status: fmt.Sprintf("%d %s", ce.Status, http.StatusText(ce.Status))}
		}
		if err != nil {
			return nil, err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return nil, &backend.FileStatusError{Path: path, Status: res.Status}
		}
		return backend.ReadFile(res.Body)
	})
}
