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
func TestCollectKBPromptFragments_readsEveryKBInScope(t *testing.T) {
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
	got := collectKBPromptFragments(context.Background(), []string{"kb-a", "kb-b", "kb-c"}, load)
	if !strings.Contains(got.Instructions, "先给结论。") ||
		!strings.Contains(got.Instructions, "注明依据。") {
		t.Fatalf("guidance = %q, want both KB instructions", got.Instructions)
	}
}

// A KB that cannot be read must not take the whole turn down: the other
// knowledge bases still have guidance worth applying.
func TestCollectKBPromptFragments_toleratesUnreadableKB(t *testing.T) {
	load := func(_ context.Context, id string) (*types.KnowledgeBase, error) {
		if id == "broken" {
			return nil, errors.New("db down")
		}
		return &types.KnowledgeBase{
			ID:           id,
			AnswerConfig: &types.AnswerConfig{Instructions: "语气克制。"},
		}, nil
	}
	got := collectKBPromptFragments(context.Background(), []string{"broken", "ok"}, load)
	if !strings.Contains(got.Instructions, "语气克制。") {
		t.Fatalf("guidance = %q, want the readable KB's instructions", got.Instructions)
	}
}

// The same KB must not produce two different guidance strings depending on
// the order the caller happened to list the KBs in: an unstable order would
// defeat prompt caching and make answers non-reproducible.
func TestCollectKBPromptFragments_isOrderStable(t *testing.T) {
	load := func(_ context.Context, id string) (*types.KnowledgeBase, error) {
		return &types.KnowledgeBase{
			ID:           id,
			AnswerConfig: &types.AnswerConfig{Instructions: "指引 " + id},
		}, nil
	}
	first := collectKBPromptFragments(context.Background(), []string{"kb-a", "kb-b", "kb-c"}, load)
	second := collectKBPromptFragments(context.Background(), []string{"kb-c", "kb-b", "kb-a"}, load)
	if first.Instructions != second.Instructions {
		t.Fatalf("guidance is order-dependent:\n%q\nvs\n%q", first.Instructions, second.Instructions)
	}
}

// No knowledge base in scope means no guidance — and therefore no prompt noise.
func TestCollectKBPromptFragments_noKBsRendersNothing(t *testing.T) {
	load := func(context.Context, string) (*types.KnowledgeBase, error) {
		t.Fatal("must not load any KB when none are in scope")
		return nil, nil
	}
	if got := collectKBPromptFragments(context.Background(), nil, load); got.Instructions != "" ||
		got.Profile != "" {
		t.Fatalf("fragments = %+v, want empty", got)
	}
}
