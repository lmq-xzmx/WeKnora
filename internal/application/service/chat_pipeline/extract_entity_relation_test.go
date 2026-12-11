package chatpipeline

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

// The knowledge base declares which relation types it is about. A relation
// outside that vocabulary was invented by the model, and letting it into the
// graph accumulates edges nobody asked for and no query can rely on.
func TestRemoveUnknownRelation_dropsTypesOutsideTheVocabulary(t *testing.T) {
	extractor := &Extractor{template: &types.PromptTemplateStructured{
		Tags: []string{"工作于", "同事"},
	}}
	graph := &types.GraphData{Relation: []*types.GraphRelation{
		{Node1: "A", Node2: "B", Type: "工作于"},
		{Node1: "C", Node2: "D", Type: "师徒"},
		{Node1: "E", Node2: "F", Type: "同事"},
	}}

	extractor.RemoveUnknownRelation(context.Background(), graph)

	if len(graph.Relation) != 2 {
		t.Fatalf("relations = %+v, want only the two declared types", graph.Relation)
	}
	for _, r := range graph.Relation {
		if r.Type == "师徒" {
			t.Fatal("an undeclared relation type survived the filter")
		}
	}
}

// A knowledge base that declared no vocabulary has not configured the filter
// — it must not be read as "no relation is allowed", or every relation the
// extractor found would be silently dropped.
func TestRemoveUnknownRelation_keepsEverythingWhenNoVocabularyIsConfigured(t *testing.T) {
	for _, tags := range [][]string{nil, {}, {""}, {"  "}} {
		extractor := &Extractor{template: &types.PromptTemplateStructured{Tags: tags}}
		graph := &types.GraphData{Relation: []*types.GraphRelation{
			{Node1: "A", Node2: "B", Type: "任意关系"},
		}}

		extractor.RemoveUnknownRelation(context.Background(), graph)

		if len(graph.Relation) != 1 {
			t.Fatalf("tags=%v: relations = %+v, want the relation kept", tags, graph.Relation)
		}
	}
}

// Surrounding whitespace in the vocabulary must not make a declared type
// look undeclared — the model emits "工作于 " often enough.
func TestRemoveUnknownRelation_toleratesWhitespace(t *testing.T) {
	extractor := &Extractor{template: &types.PromptTemplateStructured{
		Tags: []string{" 工作于 "},
	}}
	graph := &types.GraphData{Relation: []*types.GraphRelation{
		{Node1: "A", Node2: "B", Type: "工作于"},
	}}

	extractor.RemoveUnknownRelation(context.Background(), graph)

	if len(graph.Relation) != 1 {
		t.Fatalf("relations = %+v, want the declared type kept", graph.Relation)
	}
}
