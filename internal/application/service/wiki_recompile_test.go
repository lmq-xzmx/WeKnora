package service

import (
	"context"
	"testing"

	"github.com/hibiken/asynq"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// fakeStalePageRepo serves a fixed set of stale pages with their sources.
type fakeStalePageRepo struct {
	interfaces.WikiPageRepository

	pages []*types.WikiPage
	// reasons records the stale reasons the recompile set.
	reasons map[string]string
}

func (f *fakeStalePageRepo) ListStalePagesWithSources(
	_ context.Context, _ string, _ int,
) ([]*types.WikiPage, error) {
	return f.pages, nil
}

func (f *fakeStalePageRepo) SetStaleReason(
	_ context.Context, _ string, slug string, reason string,
) error {
	if f.reasons == nil {
		f.reasons = map[string]string{}
	}
	f.reasons[slug] = reason
	return nil
}

// fakeTaskEnqueuer records the enqueued asynq tasks.
type fakeTaskEnqueuer struct {
	interfaces.TaskEnqueuer

	enqueued int
}

func (f *fakeTaskEnqueuer) Enqueue(_ *asynq.Task, _ ...asynq.Option) (*asynq.TaskInfo, error) {
	f.enqueued++
	return nil, nil
}

// fakePendingOps records the pending ops and answers the guard query the
// ingest path uses to decide whether a KB is still active.
type fakePendingOps struct {
	interfaces.TaskPendingOpsRepository

	ops []*types.TaskPendingOp
}

func (f *fakePendingOps) Enqueue(_ context.Context, op *types.TaskPendingOp) error {
	f.ops = append(f.ops, op)
	return nil
}

// TestRecompileStalePagesQueuesSourceDocuments 断言「重新编译过期页」把过期页
// 引用的**源文档**重新排队，而不是把页本身排队 —— 页是由文档重新生成的。
func TestRecompileStalePagesQueuesSourceDocuments(t *testing.T) {
	repo := &fakeStalePageRepo{pages: []*types.WikiPage{
		{ID: "p1", Slug: "concept/a", SourceRefs: types.StringArray{"doc-1|标题一"}},
		{ID: "p2", Slug: "concept/b", SourceRefs: types.StringArray{"doc-1|标题一", "doc-2|标题二"}},
		{ID: "p3", Slug: "concept/c", SourceRefs: types.StringArray{}}, // 手写页：没有源
	}}
	pending := &fakePendingOps{}
	task := &fakeTaskEnqueuer{}
	svc := NewWikiRecompileService(repo, task, pending)

	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
	result, err := svc.RecompileStalePages(ctx, "kb1", 100)
	if err != nil {
		t.Fatalf("recompile: %v", err)
	}

	if result.Pages != 3 {
		t.Fatalf("expected 3 stale pages, got %d", result.Pages)
	}
	if result.Documents != 2 {
		t.Fatalf("expected 2 distinct source documents, got %d (%v)", result.Documents, result.KnowledgeIDs)
	}
	if result.Skipped != 1 {
		t.Fatalf("expected 1 page without sources to be skipped, got %d", result.Skipped)
	}
	if len(result.KnowledgeIDs) != 2 ||
		result.KnowledgeIDs[0] != "doc-1" || result.KnowledgeIDs[1] != "doc-2" {
		t.Fatalf("unexpected knowledge ids: %v", result.KnowledgeIDs)
	}
	// 重编译排队后，这些页的理由应变成 recompile_pending —— 重编译跑完仍然是
	// 这个理由，就说明「源文档已经不再产出这一页」，和「还没重编译」不是一回事。
	if repo.reasons["concept/a"] != WikiStaleReasonRecompilePending {
		t.Fatalf("expected recompile_pending for concept/a, got %q", repo.reasons["concept/a"])
	}
	if repo.reasons["concept/c"] != "" {
		t.Fatalf("a page without sources must not be marked recompile_pending, got %q",
			repo.reasons["concept/c"])
	}

	// 每个源文档排一条 pending op，dedup key 就是文档 id。
	if len(pending.ops) != 2 {
		t.Fatalf("expected 2 pending ops, got %d", len(pending.ops))
	}
	for _, op := range pending.ops {
		if op.DedupKey != "doc-1" && op.DedupKey != "doc-2" {
			t.Fatalf("unexpected dedup key: %s", op.DedupKey)
		}
		if op.ScopeID != "kb1" {
			t.Fatalf("pending op scoped to %s, want kb1", op.ScopeID)
		}
		if op.TenantID != 7 {
			t.Fatalf("pending op tenant %d, want 7", op.TenantID)
		}
	}
}

// TestRecompileStalePagesRequiresTenant 断言没有租户上下文时不排队 ——
// 跨租户把任务投进 ingest 是不可接受的，宁可报错。
func TestRecompileStalePagesRequiresTenant(t *testing.T) {
	repo := &fakeStalePageRepo{pages: []*types.WikiPage{
		{ID: "p1", Slug: "concept/a", SourceRefs: types.StringArray{"doc-1"}},
	}}
	pending := &fakePendingOps{}
	svc := NewWikiRecompileService(repo, &fakeTaskEnqueuer{}, pending)

	if _, err := svc.RecompileStalePages(context.Background(), "kb1", 100); err == nil {
		t.Fatal("expected an error when the tenant is missing")
	}
	if len(pending.ops) != 0 {
		t.Fatalf("nothing should be queued without a tenant, got %d ops", len(pending.ops))
	}
}

// TestKnowledgeIDsFromSourceRefs 断言两种源引用形态都能取出文档 id：
// "<id>|<title>"（现役）与裸 "<id>"（早期写入的行）。
func TestKnowledgeIDsFromSourceRefs(t *testing.T) {
	cases := []struct {
		name string
		refs types.StringArray
		want []string
	}{
		{"id and title", types.StringArray{"doc-1|标题"}, []string{"doc-1"}},
		{"bare id", types.StringArray{"doc-2"}, []string{"doc-2"}},
		{"mixed", types.StringArray{"doc-1|标题", "doc-2", "  "}, []string{"doc-1", "doc-2"}},
		{"empty", types.StringArray{}, nil},
	}
	for _, tc := range cases {
		got := knowledgeIDsFromSourceRefs(tc.refs)
		if len(got) != len(tc.want) {
			t.Fatalf("%s: expected %v, got %v", tc.name, tc.want, got)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Fatalf("%s: expected %v, got %v", tc.name, tc.want, got)
			}
		}
	}
}
