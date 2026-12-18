package backend

import "context"

// MangaOrigin identifies a library entry at its source by the source ID on this server and the entry's source URL.
type MangaOrigin struct {
	ID          int
	Source, URL string
}

// OriginIndex records a server's library entries and source identities. Mihon maps source IDs to the declared decimal Mihon source IDs.
// A matching Mihon source ID and matching source URL identify the same entry across servers.
type OriginIndex struct {
	Manga []MangaOrigin
	Mihon map[string][]string
}

// Origins returns library and source identities for matching entries when switching servers.
type Origins interface {
	Origins(ctx context.Context) (OriginIndex, error)
}

// MangaRef identifies an entry across Mihon-compatible servers by its declared decimal Mihon source ID and source URL.
// Include the name for cases where the destination server needs to create the entry.
type MangaRef struct {
	ID         int // Entry ID on its own server.
	Mihon, URL string
	Title      string
	SourceName string
}

// OriginLookup resolves identities by entry ID, including entries outside the library. Omit missing entries.
type OriginLookup interface {
	MangaOrigins(ctx context.Context, ids []int) ([]MangaRef, error)
}

// OriginResolver resolves identities on this server, creating missing entries without adding them to the library. Return IDs in input order.
type OriginResolver interface {
	ResolveOrigins(ctx context.Context, refs []MangaRef) ([]int, error)
}
