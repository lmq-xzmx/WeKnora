package service

import (
	"context"
	"sort"
	"strings"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

// kbPromptFragments holds the two per-knowledge-base fragments the answering
// paths need: the operator-written answer instructions, and the generated
// self-introduction of the knowledge base.
type kbPromptFragments struct {
	// Instructions is the answer-stage guidance, rendered and ready to append
	// to a system prompt.
	Instructions string
	// Profile is the generated knowledge-base self-introduction, rendered and
	// ready to append to a system prompt.
	Profile string
}

// collectKBPromptFragments loads every knowledge base in scope once and
// renders both fragments from it.
//
// It is resolved once per request, at the entry point, so the Agent path and
// the ordinary QA path quote exactly the same guidance: the same KB must not
// produce two different "house styles" depending on which pipeline answered.
//
// Knowledge bases are visited in a stable order so the rendered fragments do
// not change between runs (an unstable order would defeat prompt caching and
// make answers non-reproducible).
//
// loadKB returns nil (without an error) for a KB that cannot be read; the
// caller decides how a missing KB is reported.
func collectKBPromptFragments(
	ctx context.Context,
	kbIDs []string,
	loadKB func(context.Context, string) (*types.KnowledgeBase, error),
) kbPromptFragments {
	if len(kbIDs) == 0 || loadKB == nil {
		return kbPromptFragments{}
	}
	unique := make(map[string]struct{}, len(kbIDs))
	for _, id := range kbIDs {
		if id = strings.TrimSpace(id); id != "" {
			unique[id] = struct{}{}
		}
	}
	if len(unique) == 0 {
		return kbPromptFragments{}
	}
	ids := make([]string, 0, len(unique))
	for id := range unique {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	instructionParts := make([]string, 0, len(ids))
	profileParts := make([]string, 0, len(ids))
	for _, id := range ids {
		kb, err := loadKB(ctx, id)
		if err != nil {
			logger.Warnf(ctx, "collectKBPromptFragments: failed to load KB %s: %v", id, err)
			continue
		}
		if kb == nil {
			continue
		}
		if fragment := kb.AnswerConfig.AnswerInstructionsPrompt(); fragment != "" {
			instructionParts = append(instructionParts, fragment)
		}
		if fragment := kb.GeneratedProfile.KnowledgeBaseProfilePrompt(); fragment != "" {
			profileParts = append(profileParts, fragment)
		}
	}
	return kbPromptFragments{
		Instructions: strings.Join(instructionParts, "\n\n"),
		Profile:      strings.Join(profileParts, "\n\n"),
	}
}

// resolveAnswerInstructions collects the answer-stage guidance and the
// generated knowledge-base profile for the ordinary QA path.
func (s *sessionService) resolveAnswerInstructions(
	ctx context.Context, kbIDs []string,
) kbPromptFragments {
	if s == nil || s.knowledgeBaseService == nil {
		return kbPromptFragments{}
	}
	return collectKBPromptFragments(ctx, kbIDs, s.knowledgeBaseService.GetKnowledgeBaseByID)
}

// resolveAgentAnswerInstructions is the Agent-side counterpart of
// resolveAnswerInstructions. It reads the same KB-level guidance, so an
// Agent and a plain QA session bound to the same KB answer in the same voice.
func (s *agentService) resolveAgentAnswerInstructions(
	ctx context.Context, kbIDs []string,
) kbPromptFragments {
	if s == nil || s.knowledgeBaseService == nil {
		return kbPromptFragments{}
	}
	return collectKBPromptFragments(ctx, kbIDs, s.knowledgeBaseService.GetKnowledgeBaseByID)
}

// agentAnswerKBIDs returns the knowledge bases whose answer-stage guidance
// applies to this Agent turn. It uses the same scope resolution as the
// prompt's knowledge-base block, so the guidance and the KB list the model
// sees can never describe different sets.
func (s *agentService) agentAnswerKBIDs(config *types.AgentConfig) []string {
	kbIDs, _ := knowledgeBaseScopesForPrompt(config)
	return kbIDs
}
