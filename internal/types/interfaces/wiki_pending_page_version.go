package interfaces

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
)

// WikiPendingPageVersionRepository stores page versions that were generated
// but not published yet (the P1-5 publication gate for updates of
// already-published pages).
type WikiPendingPageVersionRepository interface {
	// Stage stores a generated version as pending. One page has at most one
	// pending version: a newer generation supersedes the older pending row.
	Stage(ctx context.Context, pending *types.WikiPendingPageVersion) (*types.WikiPendingPageVersion, error)

	// List returns the pending versions of a KB, newest first.
	List(ctx context.Context, kbID string, status string, limit int) ([]*types.WikiPendingPageVersion, error)

	// Get returns one pending version of a KB.
	Get(ctx context.Context, kbID string, id string) (*types.WikiPendingPageVersion, error)

	// MarkStatus closes a pending version (approved / rejected).
	MarkStatus(ctx context.Context, kbID string, id string, status string) error

	// CountPending counts the versions waiting for review in a KB.
	CountPending(ctx context.Context, kbID string) (int64, error)
}
