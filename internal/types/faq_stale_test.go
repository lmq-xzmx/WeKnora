package types

import (
	"encoding/json"
	"sync"
	"testing"

	"gorm.io/gorm/schema"
)

func intPtr(v int) *int { return &v }

// A question authored for an older body must not be treated as current:
// the text it describes no longer exists.
func TestIsQuestionCurrent_detectsOlderRevision(t *testing.T) {
	meta := &DocumentChunkMetadata{
		GeneratedQuestions: []GeneratedQuestion{
			{ID: "q1", Question: "旧问题", ContentRevision: intPtr(0)},
			{ID: "q2", Question: "新问题", ContentRevision: intPtr(2)},
		},
		GeneratedQuestionsRevision: 2,
	}
	if meta.IsQuestionCurrent(meta.GeneratedQuestions[0], 2) {
		t.Fatal("question from revision 0 must not be current at revision 2")
	}
	if !meta.IsQuestionCurrent(meta.GeneratedQuestions[1], 2) {
		t.Fatal("question from revision 2 must be current at revision 2")
	}
}

// Legacy rows carry no per-question revision and fall back to the
// metadata-level revision.
func TestIsQuestionCurrent_legacyFallsBackToMetadataRevision(t *testing.T) {
	meta := &DocumentChunkMetadata{
		GeneratedQuestions:         []GeneratedQuestion{{ID: "q1", Question: "旧格式问题"}},
		GeneratedQuestionsRevision: 1,
	}
	if !meta.IsQuestionCurrent(meta.GeneratedQuestions[0], 1) {
		t.Fatal("legacy question must be current when metadata revision matches")
	}
	if meta.IsQuestionCurrent(meta.GeneratedQuestions[0], 2) {
		t.Fatal("legacy question must not be current after the body changed")
	}
}

func TestStaleAndCurrentGeneratedQuestions_partition(t *testing.T) {
	meta := &DocumentChunkMetadata{
		GeneratedQuestions: []GeneratedQuestion{
			{ID: "old", Question: "旧", ContentRevision: intPtr(0)},
			{ID: "new", Question: "新", ContentRevision: intPtr(3)},
		},
	}
	stale := meta.StaleGeneratedQuestions(3)
	if len(stale) != 1 || stale[0].ID != "old" {
		t.Fatalf("stale set = %+v, want only 'old'", stale)
	}
	current := meta.CurrentGeneratedQuestions(3)
	if len(current) != 1 || current[0].ID != "new" {
		t.Fatalf("current set = %+v, want only 'new'", current)
	}
}

// Nothing stale means nothing to withdraw from the index.
func TestCurrentGeneratedQuestions_allCurrentReturnsAll(t *testing.T) {
	meta := &DocumentChunkMetadata{
		GeneratedQuestions: []GeneratedQuestion{
			{ID: "a", ContentRevision: intPtr(1)},
			{ID: "b", ContentRevision: intPtr(1)},
		},
	}
	if got := meta.StaleGeneratedQuestions(1); len(got) != 0 {
		t.Fatalf("stale set = %+v, want empty", got)
	}
	if got := meta.CurrentGeneratedQuestions(1); len(got) != 2 {
		t.Fatalf("current set = %+v, want both", got)
	}
}

// The chunk-level marker must be derived, never persisted: it describes the
// relation between the metadata and the current body, so it is recomputed on
// every read. It is exposed to API clients but must not become a DB column.
func TestMarkStaleGeneratedQuestions_isDerivedNotPersisted(t *testing.T) {
	meta := &DocumentChunkMetadata{
		GeneratedQuestions: []GeneratedQuestion{
			{ID: "old", Question: "旧", ContentRevision: intPtr(0)},
			{ID: "new", Question: "新", ContentRevision: intPtr(1)},
		},
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	chunk := &Chunk{ID: "c", ContentRevision: 1, Metadata: JSON(raw)}
	chunk.MarkStaleGeneratedQuestions()
	if len(chunk.StaleGeneratedQuestions) != 1 || chunk.StaleGeneratedQuestions[0] != "old" {
		t.Fatalf("stale ids = %+v, want ['old']", chunk.StaleGeneratedQuestions)
	}

	// API clients must be able to see the marker.
	payload, err := json.Marshal(chunk)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatal(err)
	}
	if _, ok := decoded["stale_generated_questions"]; !ok {
		t.Fatal("stale marker must be exposed to API clients")
	}

	// It must never become a database column: the value is derived per read.
	parsed, err := schema.Parse(&Chunk{}, &sync.Map{}, schema.NamingStrategy{})
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range parsed.Fields {
		if field.Name != "StaleGeneratedQuestions" {
			continue
		}
		if field.DataType != "" {
			t.Fatalf("stale marker must not be persisted as a column, got %q", field.DataType)
		}
		if field.Creatable || field.Updatable {
			t.Fatal("stale marker must not be written to the database")
		}
	}
}

// A chunk with no metadata has no questions, so nothing is stale.
func TestMarkStaleGeneratedQuestions_noMetadata(t *testing.T) {
	chunk := &Chunk{ID: "c"}
	chunk.MarkStaleGeneratedQuestions()
	if len(chunk.StaleGeneratedQuestions) != 0 {
		t.Fatalf("stale ids = %+v, want empty", chunk.StaleGeneratedQuestions)
	}
}
