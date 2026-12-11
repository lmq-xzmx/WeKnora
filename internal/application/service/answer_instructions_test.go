package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

// A KB's answer-stage guidance must reach the ordinary QA path, otherwise the
// slot is another empty form: the administrator writes it, nothing reads it.
func TestCollectAnswerInstructions_readsEveryKBInScope(t *testing.T) {
	kbs := map[string]*types.KnowledgeBase{
		"kb-a": {ID: "kb-a", AnswerConfig: &types.AnswerConfig{Instructions: "先给结论。"}},
		"kb-b": {ID: "kb-b", AnswerConfig: &types.AnswerConfig{Instructions: "注明依据。"}},
		"kb-c": {ID: "kb-c"}, // no guidance
	}
	load := func(_ context.Context, id string) (*types.KnowledgeBase, error) {
		kb, ok := kbs[id]
		if !ok {
			return nil, errors.New("not found")
		}
		return kb, nil
	}
	got := collectAnswerInstructions(context.Background(), []string{"kb-a", "kb-b", "kb-c"}, load)
	if !strings.Contains(got, "先给结论。") || !strings.Contains(got, "注明依据。") {
		t.Fatalf("guidance = %q, want both KB instructions", got)
	}
}

// A KB that cannot be read must not take the whole turn down: the other
// knowledge bases still have guidance worth applying.
func TestCollectAnswerInstructions_toleratesUnreadableKB(t *testing.T) {
	load := func(_ context.Context, id string) (*types.KnowledgeBase, error) {
		if id == "broken" {
			return nil, errors.New("db down")
		}
		return &types.KnowledgeBase{
			ID:           id,
			AnswerConfig: &types.AnswerConfig{Instructions: "语气克制。"},
		}, nil
	}
	got := collectAnswerInstructions(context.Background(), []string{"broken", "ok"}, load)
	if !strings.Contains(got, "语气克制。") {
		t.Fatalf("guidance = %q, want the readable KB's instructions", got)
	}
}

// The same KB must not produce two different guidance strings depending on
// the order the caller happened to list the KBs in: an unstable order would
// defeat prompt caching and make answers non-reproducible.
func TestCollectAnswerInstructions_isOrderStable(t *testing.T) {
	load := func(_ context.Context, id string) (*types.KnowledgeBase, error) {
		return &types.KnowledgeBase{
			ID:           id,
			AnswerConfig: &types.AnswerConfig{Instructions: "指引 " + id},
		}, nil
	}
	first := collectAnswerInstructions(context.Background(), []string{"kb-a", "kb-b", "kb-c"}, load)
	second := collectAnswerInstructions(context.Background(), []string{"kb-c", "kb-b", "kb-a"}, load)
	if first != second {
		t.Fatalf("guidance is order-dependent:\n%q\nvs\n%q", first, second)
	}
}

// No knowledge base in scope means no guidance — and therefore no prompt noise.
func TestCollectAnswerInstructions_noKBsRendersNothing(t *testing.T) {
	load := func(context.Context, string) (*types.KnowledgeBase, error) {
		t.Fatal("must not load any KB when none are in scope")
		return nil, nil
	}
	if got := collectAnswerInstructions(context.Background(), nil, load); got != "" {
		t.Fatalf("guidance = %q, want empty", got)
	}
}
