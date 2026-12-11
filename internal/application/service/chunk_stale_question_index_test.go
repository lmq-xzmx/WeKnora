package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// recordingIndexEngine captures what the chunk service asks the vector store
// to index, so a test can assert which retrieval aliases survive a rebuild.
type recordingIndexEngine struct {
	indexed []*types.IndexInfo
	deleted [][]string
}

func (e *recordingIndexEngine) EngineType() types.RetrieverEngineType {
	return types.PostgresRetrieverEngineType
}
func (e *recordingIndexEngine) Retrieve(context.Context, types.RetrieveParams) ([]*types.RetrieveResult, error) {
	return nil, nil
}
func (e *recordingIndexEngine) Support() []types.RetrieverType { return nil }
func (e *recordingIndexEngine) Index(
	_ context.Context, _ embedding.Embedder, _ *types.IndexInfo, _ []types.RetrieverType,
) error {
	return nil
}
func (e *recordingIndexEngine) BatchIndex(
	_ context.Context, _ embedding.Embedder, items []*types.IndexInfo, _ []types.RetrieverType,
) error {
	e.indexed = append(e.indexed, items...)
	return nil
}
func (e *recordingIndexEngine) EstimateStorageSize(
	context.Context, embedding.Embedder, []*types.IndexInfo, []types.RetrieverType,
) int64 {
	return 0
}
func (e *recordingIndexEngine) CopyIndices(
	context.Context, string, map[string]string, map[string]string, string, int, string,
) error {
	return nil
}
func (e *recordingIndexEngine) DeleteByChunkIDList(
	_ context.Context, ids []string, _ int, _ string,
) error {
	e.deleted = append(e.deleted, ids)
	return nil
}
func (e *recordingIndexEngine) DeleteBySourceIDList(
	context.Context, []string, int, string,
) error {
	return nil
}
func (e *recordingIndexEngine) DeleteByKnowledgeIDList(
	context.Context, []string, int, string,
) error {
	return nil
}
func (e *recordingIndexEngine) BatchUpdateChunkEnabledStatus(
	context.Context, map[string]bool,
) error {
	return nil
}
func (e *recordingIndexEngine) BatchUpdateChunkTagID(
	context.Context, map[string]string,
) error {
	return nil
}

func (e *recordingIndexEngine) questionSources() []string {
	out := make([]string, 0, len(e.indexed))
	for _, item := range e.indexed {
		if item.SourceID != item.ChunkID {
			out = append(out, item.SourceID)
		}
	}
	return out
}

func staleQuestionChunkRepo(t *testing.T, chunk *types.Chunk) *editableChunkRepo {
	t.Helper()
	return &editableChunkRepo{chunk: chunk}
}

func chunkWithQuestions(t *testing.T, revision int, questions []types.GeneratedQuestion) *types.Chunk {
	t.Helper()
	meta := &types.DocumentChunkMetadata{
		GeneratedQuestions:         questions,
		GeneratedQuestionsRevision: revision,
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	return &types.Chunk{
		ID: "chunk", TenantID: 1, KnowledgeID: "knowledge", KnowledgeBaseID: "kb",
		Content: "body", SourceContent: "body", ContentRevision: revision,
		ChunkType: types.ChunkTypeText, IsEnabled: true, IndexStatus: "ready",
		Metadata: types.JSON(raw),
	}
}

// A question authored for an older body must not be re-indexed: the text it
// asks about no longer exists, so keeping it as a recall alias would answer
// a question the body never asked.
func TestSyncChunkIndexDropsStaleGeneratedQuestions(t *testing.T) {
	oldRevision := 2
	currentRevision := 3
	engine := &recordingIndexEngine{}
	chunk := chunkWithQuestions(t, oldRevision, []types.GeneratedQuestion{
		{ID: "old", Question: "旧问题", ContentRevision: &oldRevision},
		{ID: "new", Question: "新问题", ContentRevision: &currentRevision},
	})
	// The body moved on after the questions were written.
	chunk.ContentRevision = currentRevision
	chunk.Content = "new body"
	chunk.SourceContent = "body"

	svc := &chunkService{
		chunkRepository: staleQuestionChunkRepo(t, chunk),
		knowledgeRepo:   editableChunkKnowledgeRepo{},
		kbRepository:    staleQuestionKBRepo{},
		modelService:    staleQuestionModelService{},
		retrieveEngine:  staleQuestionRegistry{engine: engine},
		ownership:       staleQuestionOwnership{},
	}

	if err := svc.syncChunkIndex(context.Background(), chunk); err != nil {
		t.Fatalf("syncChunkIndex: %v", err)
	}
	sources := engine.questionSources()
	if len(sources) != 1 {
		t.Fatalf("indexed question aliases = %v, want exactly the current one", sources)
	}
	if sources[0] != types.GeneratedQuestionSourceID(chunk.ID, "new") {
		t.Fatalf("indexed alias = %q, want the current question", sources[0])
	}
}

// The chunk body itself must still be indexed — withdrawing a stale alias
// must not take the source text out of the recall surface.
func TestSyncChunkIndexKeepsBodyWhenDroppingStaleQuestions(t *testing.T) {
	revision := 1
	engine := &recordingIndexEngine{}
	chunk := chunkWithQuestions(t, revision, []types.GeneratedQuestion{
		{ID: "old", Question: "旧问题", ContentRevision: &revision},
	})
	chunk.ContentRevision = 2

	svc := &chunkService{
		chunkRepository: staleQuestionChunkRepo(t, chunk),
		knowledgeRepo:   editableChunkKnowledgeRepo{},
		kbRepository:    staleQuestionKBRepo{},
		modelService:    staleQuestionModelService{},
		retrieveEngine:  staleQuestionRegistry{engine: engine},
		ownership:       staleQuestionOwnership{},
	}
	if err := svc.syncChunkIndex(context.Background(), chunk); err != nil {
		t.Fatalf("syncChunkIndex: %v", err)
	}
	bodyFound := false
	for _, item := range engine.indexed {
		if item.SourceID == chunk.ID {
			bodyFound = true
		}
	}
	if !bodyFound {
		t.Fatal("chunk body must stay indexed")
	}
}

// All questions current: nothing is withdrawn.
func TestSyncChunkIndexKeepsAllCurrentQuestions(t *testing.T) {
	revision := 4
	engine := &recordingIndexEngine{}
	chunk := chunkWithQuestions(t, revision, []types.GeneratedQuestion{
		{ID: "a", Question: "问题 A", ContentRevision: &revision},
		{ID: "b", Question: "问题 B", ContentRevision: &revision},
	})

	svc := &chunkService{
		chunkRepository: staleQuestionChunkRepo(t, chunk),
		knowledgeRepo:   editableChunkKnowledgeRepo{},
		kbRepository:    staleQuestionKBRepo{},
		modelService:    staleQuestionModelService{},
		retrieveEngine:  staleQuestionRegistry{engine: engine},
		ownership:       staleQuestionOwnership{},
	}
	if err := svc.syncChunkIndex(context.Background(), chunk); err != nil {
		t.Fatalf("syncChunkIndex: %v", err)
	}
	if got := len(engine.questionSources()); got != 2 {
		t.Fatalf("indexed question aliases = %d, want 2", got)
	}
}

var _ interfaces.RetrieveEngineService = (*recordingIndexEngine)(nil)
