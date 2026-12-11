package service

import (
	"context"

	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// staleQuestionKBRepo serves a vector-enabled knowledge base so the chunk
// service takes the embedding path.
type staleQuestionKBRepo struct {
	interfaces.KnowledgeBaseRepository
}

func (staleQuestionKBRepo) GetKnowledgeBaseByID(context.Context, string) (*types.KnowledgeBase, error) {
	storeID := "00000000-0000-0000-0000-000000000001"
	return &types.KnowledgeBase{
		ID: "kb", TenantID: 1, Type: "document",
		EmbeddingModelID: "emb",
		VectorStoreID:    &storeID,
		IndexingStrategy: types.DefaultIndexingStrategy(),
	}, nil
}

// staleQuestionModelService returns a fixed-dimension embedder.
type staleQuestionModelService struct {
	interfaces.ModelService
}

func (staleQuestionModelService) GetEmbeddingModel(
	context.Context, string,
) (embedding.Embedder, error) {
	return dimensionTestEmbedder{name: "test-embedder", dimensions: 768}, nil
}

// staleQuestionRegistry serves the recording engine for the store the test
// knowledge base is bound to.
type staleQuestionRegistry struct {
	engine interfaces.RetrieveEngineService
}

func (r staleQuestionRegistry) Register(interfaces.RetrieveEngineService) error { return nil }
func (r staleQuestionRegistry) GetRetrieveEngineService(
	types.RetrieverEngineType,
) (interfaces.RetrieveEngineService, error) {
	return r.engine, nil
}
func (r staleQuestionRegistry) GetAllRetrieveEngineServices() []interfaces.RetrieveEngineService {
	return nil
}
func (r staleQuestionRegistry) GetByStoreID(string) (interfaces.RetrieveEngineService, error) {
	return r.engine, nil
}
func (r staleQuestionRegistry) GetOrLoadByStoreID(
	context.Context, uint64, string,
) (interfaces.RetrieveEngineService, error) {
	return r.engine, nil
}

// staleQuestionOwnership grants access to every store the test uses.
type staleQuestionOwnership struct{}

func (staleQuestionOwnership) StoreOwnedBy(
	context.Context, string, uint64,
) (bool, error) {
	return true, nil
}
