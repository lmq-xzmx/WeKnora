package repository

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/testutil"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// setupDocNoteTestDB opens a PostgreSQL test database with the doc_notes
// table.
func setupDocNoteTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	return testutil.OpenTestDB(t, &types.DocNote{})
}

func newDocNote(tenantID uint64, kbID string, targetID string, blockID string, parentID string) *types.DocNote {
	return &types.DocNote{
		TenantID:        tenantID,
		KnowledgeBaseID: kbID,
		TargetType:      types.DocNoteTargetKnowledge,
		TargetID:        targetID,
		BlockID:         blockID,
		Quote:           "quote",
		Content:         "content",
		ParentID:        parentID,
		UserID:          "user-1",
		UserName:        "Alice",
	}
}

// A note and its replies must come back as one thread, not as three loose
// rows. The UI renders a thread as a unit next to its block, so the
// stitching is not a convenience — it is the contract.
func TestListThreadsStitchesRepliesUnderRoot(t *testing.T) {
	db := setupDocNoteTestDB(t)
	repo := NewDocNoteRepository(db)
	ctx := context.Background()

	kbID := uuid.New().String()
	targetID := uuid.New().String()

	root := newDocNote(1, kbID, targetID, "h:aaa", "")
	require.NoError(t, repo.Create(ctx, root))

	reply1 := newDocNote(1, kbID, targetID, "h:aaa", root.ID)
	require.NoError(t, repo.Create(ctx, reply1))
	reply2 := newDocNote(1, kbID, targetID, "h:aaa", root.ID)
	require.NoError(t, repo.Create(ctx, reply2))

	// A second, unrelated root on the same target.
	other := newDocNote(1, kbID, targetID, "h:bbb", "")
	require.NoError(t, repo.Create(ctx, other))

	threads, err := repo.ListThreads(ctx, 1, kbID, types.DocNoteTargetKnowledge, targetID)
	require.NoError(t, err)
	require.Len(t, threads, 2)
	require.Len(t, threads[0].Replies, 2)
	require.Len(t, threads[1].Replies, 0)
	require.Equal(t, "h:aaa", threads[0].BlockID)
	require.Equal(t, root.ID, threads[0].ID)
}

// A reply whose root is not visible must not surface as an orphan. The
// alternative — a dangling reply with no anchor to render against — would
// put a comment in the list that no block can ever point at.
func TestListThreadsDropsRepliesWithMissingRoot(t *testing.T) {
	db := setupDocNoteTestDB(t)
	repo := NewDocNoteRepository(db)
	ctx := context.Background()

	kbID := uuid.New().String()
	targetID := uuid.New().String()

	orphan := newDocNote(1, kbID, targetID, "h:aaa", uuid.New().String())
	require.NoError(t, repo.Create(ctx, orphan))

	threads, err := repo.ListThreads(ctx, 1, kbID, types.DocNoteTargetKnowledge, targetID)
	require.NoError(t, err)
	require.Empty(t, threads)
}

// Tenant isolation is the last line of defence: even if a caller somehow
// learns another tenant's note id, the query must not return it.
func TestListThreadsIsTenantScoped(t *testing.T) {
	db := setupDocNoteTestDB(t)
	repo := NewDocNoteRepository(db)
	ctx := context.Background()

	kbID := uuid.New().String()
	targetID := uuid.New().String()
	require.NoError(t, repo.Create(ctx, newDocNote(1, kbID, targetID, "h:aaa", "")))

	threads, err := repo.ListThreads(ctx, 2, kbID, types.DocNoteTargetKnowledge, targetID)
	require.NoError(t, err)
	require.Empty(t, threads)

	// And the note itself is not reachable from the other tenant.
	note, err := repo.GetByID(ctx, 2, "")
	require.Error(t, err)
	require.Nil(t, note)
}

// Deleting a root must take its replies with it. A reply that outlives its
// root has no anchor and no thread.
func TestDeleteRootRemovesReplies(t *testing.T) {
	db := setupDocNoteTestDB(t)
	repo := NewDocNoteRepository(db)
	ctx := context.Background()

	kbID := uuid.New().String()
	targetID := uuid.New().String()
	root := newDocNote(1, kbID, targetID, "h:aaa", "")
	require.NoError(t, repo.Create(ctx, root))
	reply := newDocNote(1, kbID, targetID, "h:aaa", root.ID)
	require.NoError(t, repo.Create(ctx, reply))

	deleted, err := repo.DeleteRoot(ctx, 1, root.ID)
	require.NoError(t, err)
	require.Equal(t, int64(1), deleted)

	var count int64
	require.NoError(t, db.Model(&types.DocNote{}).Count(&count).Error)
	require.Equal(t, int64(0), count)
}

// Another tenant must not be able to delete a note by guessing its id.
func TestDeleteRootIsTenantScoped(t *testing.T) {
	db := setupDocNoteTestDB(t)
	repo := NewDocNoteRepository(db)
	ctx := context.Background()

	kbID := uuid.New().String()
	targetID := uuid.New().String()
	root := newDocNote(1, kbID, targetID, "h:aaa", "")
	require.NoError(t, repo.Create(ctx, root))

	deleted, err := repo.DeleteRoot(ctx, 2, root.ID)
	require.NoError(t, err)
	require.Equal(t, int64(0), deleted)

	var count int64
	require.NoError(t, db.Model(&types.DocNote{}).Count(&count).Error)
	require.Equal(t, int64(1), count)
}

// The rate-limit counter must only count the user's own recent writes.
func TestCountCreatedSinceCountsOnlyOwnRecentWrites(t *testing.T) {
	db := setupDocNoteTestDB(t)
	repo := NewDocNoteRepository(db)
	ctx := context.Background()

	kbID := uuid.New().String()
	targetID := uuid.New().String()

	mine := newDocNote(1, kbID, targetID, "h:aaa", "")
	mine.UserID = "user-1"
	require.NoError(t, repo.Create(ctx, mine))

	theirs := newDocNote(1, kbID, targetID, "h:bbb", "")
	theirs.UserID = "user-2"
	require.NoError(t, repo.Create(ctx, theirs))

	count, err := repo.CountCreatedSince(ctx, 1, "user-1", 0)
	require.NoError(t, err)
	require.Equal(t, int64(1), count)

	count, err = repo.CountCreatedSince(ctx, 1, "user-2", 0)
	require.NoError(t, err)
	require.Equal(t, int64(1), count)

	// A window that starts in the future sees nothing.
	count, err = repo.CountCreatedSince(ctx, 1, "user-1", 4102444800)
	require.NoError(t, err)
	require.Equal(t, int64(0), count)
}
