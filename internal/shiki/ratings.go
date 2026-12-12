package shiki

import (
	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

func contentRating(value string, legacy bool) backend.ContentRating {
	switch value {
	case api.RatingAdult:
		return backend.Adult
	case api.RatingMixed:
		return backend.Mixed
	case api.RatingSafe:
		return backend.Safe
	}
	if legacy {
		return backend.Mixed
	}
	return backend.Safe
}
