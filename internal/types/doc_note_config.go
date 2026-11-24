package types

import "strings"

// DocNoteConfig holds the per-knowledge-base switches that govern the
// annotation feature and, more importantly, the pipeline that lets an
// annotation change what the system produces.
//
// # Why switches at all
//
// The annotation feature spans three very different behaviours, and which
// ones are appropriate depends entirely on what the knowledge base is for:
//
//   - A reference archive where the source documents are authoritative and
//     only humans may say what is true. There, annotations are discussion
//     only; promoting them into the corpus would let a remark become fact.
//
//   - A living handbook where the compiled pages are a draft of what the
//     organisation believes. There, annotations are the correction channel
//     and should flow back into the pages.
//
//   - A wiki maintained by hand, where a compiler rewrite would be a
//     regression. There, annotations should reach a fixer agent, not the
//     ingest pipeline.
//
// A single on/off switch cannot express those three. So every stage of the
// chain is separately switchable, and the stages that touch generated
// content default to OFF: an existing knowledge base keeps exactly the
// behaviour it has today until somebody opts in.
//
// The struct lives inside WikiConfig, which is stored as a JSON column, so
// adding a switch needs no database migration.
type DocNoteConfig struct {
	// Enabled is the master switch. When false, the annotation UI is hidden
	// and the write endpoints refuse new annotations. Existing rows are
	// kept — turning the feature off must not destroy discussion history.
	//
	// Defaults to true so that knowledge bases created before this config
	// existed keep working.
	Enabled bool `yaml:"enabled" json:"enabled"`

	// ------------------------------------------------------------------
	// Writing annotations
	// ------------------------------------------------------------------

	// AllowViewerWrite lets users without write access to the knowledge
	// base leave annotations. Review and discussion are the point of the
	// feature for many corpora, and gating them behind write access
	// defeats that.
	AllowViewerWrite bool `yaml:"allow_viewer_write" json:"allow_viewer_write"`

	// AllowedKinds restricts which kinds of annotation may be created.
	// Empty means "all kinds are allowed".
	//
	// A "comment" is a remark. A "correction" asserts the text is wrong.
	// A "fact" asserts something that is not in the text at all. A
	// "question" asks for clarification. The distinction matters because
	// only corrections and facts are candidates for promotion into the
	// corpus — a question is not an assertion.
	AllowedKinds []string `yaml:"allowed_kinds,omitempty" json:"allowed_kinds,omitempty"`

	// RateLimitPerMinute caps how many annotations one user may write per
	// minute. Zero means the built-in default (30).
	RateLimitPerMinute int `yaml:"rate_limit_per_minute,omitempty" json:"rate_limit_per_minute,omitempty"`

	// ------------------------------------------------------------------
	// Promotion — turning an annotation into knowledge
	// ------------------------------------------------------------------

	// PromoteEnabled turns on the "promote" action, which converts an
	// annotation into a first-class source document that re-enters the
	// normal ingest pipeline.
	PromoteEnabled bool `yaml:"promote_enabled" json:"promote_enabled"`

	// PromoteRequireWrite requires write access to the knowledge base to
	// promote. Promotion changes shared knowledge, so it should not be
	// available to readers. Turning this off lets any annotator promote,
	// which is only sensible for a small trusted team.
	PromoteRequireWrite bool `yaml:"promote_require_write" json:"promote_require_write"`

	// PromoteAllowedKinds restricts which annotation kinds may be
	// promoted. Empty means "correction and fact" — the kinds that carry
	// an assertion. Comments and questions are discussion, not knowledge.
	PromoteAllowedKinds []string `yaml:"promote_allowed_kinds,omitempty" json:"promote_allowed_kinds,omitempty"`

	// PromoteTargets selects where a promoted annotation may land.
	// "knowledge" — becomes a document in the knowledge base, affecting
	// retrieval and therefore chat answers.
	// "wiki_page" — is injected into the compilation of the page it was
	// written on.
	// Empty means both.
	PromoteTargets []string `yaml:"promote_targets,omitempty" json:"promote_targets,omitempty"`

	// PromoteReviseSource writes a promoted annotation into the source
	// document it was written on, as a signed and dated revision line
	// below the original passage.
	//
	// This is the correct shape. Adding a separate document instead
	// leaves two versions of the same fact in the corpus — both
	// retrievable, both citable — and when they disagree the answer
	// disagrees with itself. Revising in place leaves exactly one
	// version, with the change and its author visible right below it.
	//
	// Only applies to manual documents: an uploaded file's body lives in
	// object storage, and rewriting it means regenerating, re-parsing and
	// re-embedding the file.
	PromoteReviseSource bool `yaml:"promote_revise_source" json:"promote_revise_source"`

	// PromoteAsFirstClassSource makes a promoted annotation a real source
	// document (it is parsed, chunked, embedded and cited) rather than a
	// special side-channel payload.
	//
	// Off by default, and deliberately so. A promoted annotation that
	// becomes its own document sits *next to* the text it corrects: both
	// are retrievable, both can be cited, and when they disagree the
	// answer disagrees with itself. That is the worst thing this feature
	// can do to a reader's trust in the system.
	//
	// The correct shape is to revise the original text in place, with a
	// signed, dated note of what changed — so there is only ever one
	// version of a fact in the corpus. That path is not implemented yet;
	// until it is, this switch stays off and a promotion only reaches the
	// page it was written on.
	PromoteAsFirstClassSource bool `yaml:"promote_as_first_class_source" json:"promote_as_first_class_source"`

	// PromoteDirectToPage attaches a promoted annotation to the wiki page
	// it was written on, so that the next compilation of that page sees
	// it as source material aimed at that page.
	//
	// This is the difference between "the correction becomes part of the
	// corpus" and "the correction becomes part of the corpus AND changes
	// this particular page". The second is what a reviewer of a page
	// actually wants, and it is why a promoted annotation is not merely
	// another document in the knowledge base.
	PromoteDirectToPage bool `yaml:"promote_direct_to_page" json:"promote_direct_to_page"`

	// AutoRecompile marks the affected page as possibly out of date and
	// queues it for recompilation as soon as an annotation is promoted.
	// Turning it off means the promotion lands but the page is not flagged
	// and nothing changes until somebody asks for a recompile.
	// Recompiling spends LLM calls, so it is off by default.
	AutoRecompile bool `yaml:"auto_recompile" json:"auto_recompile"`

	// PromoteRateLimitPerMinute caps promotions per user per minute.
	// Promotion triggers compilation, so it is limited separately from
	// ordinary annotation writing. Zero means the built-in default (10).
	PromoteRateLimitPerMinute int `yaml:"promote_rate_limit_per_minute,omitempty" json:"promote_rate_limit_per_minute,omitempty"`

	// ------------------------------------------------------------------
	// Injection — how a promoted annotation reaches the compiler
	// ------------------------------------------------------------------

	// InjectionEnabled turns on feeding promoted annotations into the wiki
	// compilation.
	InjectionEnabled bool `yaml:"injection_enabled" json:"injection_enabled"`

	// InjectionChannel selects how the annotation reaches the model.
	//
	// "addition" — the promoted document's chunks are attached to the
	// page as new source material. The annotation is then grounded in the
	// same way as any other source: the compiler must cite it. This is
	// the strongest channel and the default recommendation.
	//
	// "instructions" — the annotation text is passed as a business
	// instruction for that page. It reaches the model even when the
	// citation pass does not attribute the chunk to the page, but it is
	// an instruction, so the "every new claim must be supported" rule
	// applies to it differently.
	//
	// "addition+instructions" — both. Redundant by design: the addition
	// carries the content, the instruction carries the intent ("the human
	// says this passage is wrong"), and the intent is the part the
	// compiler cannot infer from the text alone.
	InjectionChannel string `yaml:"injection_channel,omitempty" json:"injection_channel,omitempty"`

	// InjectionMaxPerPage caps how many annotations are injected into a
	// single page during one compilation. Without a cap, a heavily
	// discussed page could inject dozens of instructions and drown the
	// actual source material. Zero means the built-in default (5).
	InjectionMaxPerPage int `yaml:"injection_max_per_page,omitempty" json:"injection_max_per_page,omitempty"`

	// InjectionIncludeQuote includes the quoted passage the annotation was
	// written on, so the compiler can see what is being corrected rather
	// than only the correction.
	InjectionIncludeQuote bool `yaml:"injection_include_quote" json:"injection_include_quote"`

	// InjectionRequireReview holds the recompiled page in the pending
	// review queue instead of replacing the published text. Turning this
	// on forces a human to approve any change that originated from an
	// annotation, regardless of the knowledge base's own RequireReview
	// setting.
	InjectionRequireReview bool `yaml:"injection_require_review" json:"injection_require_review"`

	// ------------------------------------------------------------------
	// Anchors — keeping annotations attached to their text
	// ------------------------------------------------------------------

	// ReanchorEnabled re-attaches annotations after the annotated text is
	// rewritten. A content-hash anchor breaks the moment the paragraph is
	// reworded; without re-anchoring the annotation would silently stop
	// pointing at anything. This only moves annotations around, it never
	// changes content, so it is on by default.
	ReanchorEnabled bool `yaml:"reanchor_enabled" json:"reanchor_enabled"`

	// ReanchorSimilarity is the minimum similarity (0-1) between the
	// original quoted passage and a rewritten block for the annotation to
	// be re-attached to it. Zero means the built-in default (0.8).
	ReanchorSimilarity float64 `yaml:"reanchor_similarity,omitempty" json:"reanchor_similarity,omitempty"`

	// AutoResolveOnRewrite closes an annotation automatically once the
	// passage it refers to has been rewritten in a way that matches what
	// the annotation asked for. Off by default: whether a rewrite honoured
	// a note is a judgement a human should make.
	AutoResolveOnRewrite bool `yaml:"auto_resolve_on_rewrite" json:"auto_resolve_on_rewrite"`

	// ------------------------------------------------------------------
	// Surfacing — where the work queue lives
	// ------------------------------------------------------------------

	// PanelEnabled shows the annotation work queue.
	PanelEnabled bool `yaml:"panel_enabled" json:"panel_enabled"`

	// PanelScope decides what the work queue lists.
	// "page" — only the page being read.
	// "knowledge_base" — every page in the knowledge base with open
	// annotations.
	PanelScope string `yaml:"panel_scope,omitempty" json:"panel_scope,omitempty"`

	// ------------------------------------------------------------------
	// Reporting — reading the annotations as a signal
	// ------------------------------------------------------------------

	// GapReportEnabled groups annotations that make the same complaint and
	// reports them as a knowledge gap. A single annotation is an edge
	// case; three people independently correcting the same passage is a
	// defect in the corpus.
	GapReportEnabled bool `yaml:"gap_report_enabled" json:"gap_report_enabled"`

	// GapReportThreshold is how many annotations must agree before a gap
	// is reported. Zero means the built-in default (3).
	GapReportThreshold int `yaml:"gap_report_threshold,omitempty" json:"gap_report_threshold,omitempty"`
}

// Annotation kinds.
const (
	// DocNoteKindComment is a remark. It carries no assertion and is
	// never promotable.
	DocNoteKindComment = "comment"
	// DocNoteKindCorrection asserts the annotated text is wrong.
	DocNoteKindCorrection = "correction"
	// DocNoteKindFact asserts something that the annotated text does not
	// say.
	DocNoteKindFact = "fact"
	// DocNoteKindQuestion asks for clarification.
	DocNoteKindQuestion = "question"
)

// Annotation lifecycle states.
const (
	// DocNoteStatusOpen means nobody has dealt with the annotation yet.
	DocNoteStatusOpen = "open"
	// DocNoteStatusPromoted means the annotation was turned into a source
	// document.
	DocNoteStatusPromoted = "promoted"
	// DocNoteStatusResolved means a human closed it.
	DocNoteStatusResolved = "resolved"
	// DocNoteStatusStale means the passage it referred to was rewritten
	// and the annotation could not be re-attached to anything. It is
	// still open — it just lost its subject.
	DocNoteStatusStale = "stale"
)

// Injection channels.
const (
	// DocNoteInjectionAddition attaches the promoted chunks to the page
	// as source material.
	DocNoteInjectionAddition = "addition"
	// DocNoteInjectionInstructions passes the annotation as an
	// instruction for the page.
	DocNoteInjectionInstructions = "instructions"
	// DocNoteInjectionBoth does both.
	DocNoteInjectionBoth = "addition+instructions"
)

// Panel scopes.
const (
	// DocNotePanelScopePage limits the queue to the current page.
	DocNotePanelScopePage = "page"
	// DocNotePanelScopeKB lists every page in the knowledge base.
	DocNotePanelScopeKB = "knowledge_base"
)

// Built-in defaults, used when a field is left at its zero value.
const (
	DocNoteDefaultRateLimitPerMinute   = 30
	DocNoteDefaultPromoteRateLimit      = 10
	DocNoteDefaultInjectionMaxPerPage   = 5
	DocNoteDefaultReanchorSimilarity    = 0.8
	DocNoteDefaultGapReportThreshold    = 3
	DocNoteDefaultPromoteAllowedKindOne = DocNoteKindCorrection
	DocNoteDefaultPromoteAllowedKindTwo = DocNoteKindFact
)

// DefaultDocNoteConfig returns the configuration a knowledge base starts
// with.
//
// The defaults are deliberately conservative on exactly one axis: anything
// that can change generated content is off. A knowledge base that has never
// heard of this feature must behave exactly as it did before.
func DefaultDocNoteConfig() *DocNoteConfig {
	return &DocNoteConfig{
		// The feature itself is on: annotations already exist in
		// deployed knowledge bases and switching them off silently would
		// hide discussion history that users can currently see.
		Enabled:            true,
		AllowViewerWrite:   true,
		AllowedKinds:       []string{DocNoteKindComment, DocNoteKindCorrection, DocNoteKindFact, DocNoteKindQuestion},
		RateLimitPerMinute: DocNoteDefaultRateLimitPerMinute,

		PromoteEnabled:             false,
		PromoteRequireWrite:        true,
		PromoteAllowedKinds:        []string{DocNoteDefaultPromoteAllowedKindOne, DocNoteDefaultPromoteAllowedKindTwo},
		// Only the page the annotation was written on, and only by
		// revising it in place — never by adding a second, contradicting
		// document to the corpus.
		PromoteTargets:             []string{DocNoteTargetWikiPage},
		PromoteReviseSource:        false,
		PromoteAsFirstClassSource:  false,
		PromoteDirectToPage:        true,
		AutoRecompile:              false,
		PromoteRateLimitPerMinute:  DocNoteDefaultPromoteRateLimit,
		InjectionEnabled:           false,
		InjectionChannel:           DocNoteInjectionBoth,
		InjectionMaxPerPage:        DocNoteDefaultInjectionMaxPerPage,
		InjectionIncludeQuote:      true,
		InjectionRequireReview:     false,
		ReanchorEnabled:            true,
		ReanchorSimilarity:         DocNoteDefaultReanchorSimilarity,
		AutoResolveOnRewrite:       false,
		PanelEnabled:               true,
		PanelScope:                 DocNotePanelScopePage,
		GapReportEnabled:           false,
		GapReportThreshold:         DocNoteDefaultGapReportThreshold,
	}
}

// NormalizeDocNoteConfig fills in defaults for unset fields and drops
// values that are not recognised.
//
// It is called on every read of the configuration, so a knowledge base
// whose stored JSON predates a switch behaves as if the switch had its
// default value. That keeps old rows valid without a migration.
func NormalizeDocNoteConfig(cfg *DocNoteConfig) *DocNoteConfig {
	out := DefaultDocNoteConfig()
	if cfg == nil {
		return out
	}

	// Booleans: a stored false is a deliberate false and must survive.
	// Only Enabled is special-cased, because a config written before the
	// field existed has no way to express "true".
	out.Enabled = cfg.Enabled
	out.AllowViewerWrite = cfg.AllowViewerWrite
	out.PromoteEnabled = cfg.PromoteEnabled
	out.PromoteRequireWrite = cfg.PromoteRequireWrite
	out.PromoteReviseSource = cfg.PromoteReviseSource
	out.PromoteAsFirstClassSource = cfg.PromoteAsFirstClassSource
	out.PromoteDirectToPage = cfg.PromoteDirectToPage
	out.AutoRecompile = cfg.AutoRecompile
	out.InjectionEnabled = cfg.InjectionEnabled
	out.InjectionIncludeQuote = cfg.InjectionIncludeQuote
	out.InjectionRequireReview = cfg.InjectionRequireReview
	out.ReanchorEnabled = cfg.ReanchorEnabled
	out.AutoResolveOnRewrite = cfg.AutoResolveOnRewrite
	out.PanelEnabled = cfg.PanelEnabled
	out.GapReportEnabled = cfg.GapReportEnabled

	// Slices: empty means "all" for AllowedKinds and "the default two"
	// for PromoteAllowedKinds, so an empty stored slice falls back.
	out.AllowedKinds = normalizeDocNoteKinds(cfg.AllowedKinds, out.AllowedKinds)
	out.PromoteAllowedKinds = normalizeDocNoteKinds(cfg.PromoteAllowedKinds, out.PromoteAllowedKinds)
	out.PromoteTargets = normalizeDocNoteTargets(cfg.PromoteTargets, out.PromoteTargets)

	// Numbers: zero means "use the default".
	if cfg.RateLimitPerMinute > 0 {
		out.RateLimitPerMinute = cfg.RateLimitPerMinute
	}
	if cfg.PromoteRateLimitPerMinute > 0 {
		out.PromoteRateLimitPerMinute = cfg.PromoteRateLimitPerMinute
	}
	if cfg.InjectionMaxPerPage > 0 {
		out.InjectionMaxPerPage = cfg.InjectionMaxPerPage
	}
	if cfg.ReanchorSimilarity > 0 {
		out.ReanchorSimilarity = cfg.ReanchorSimilarity
	}
	if cfg.GapReportThreshold > 0 {
		out.GapReportThreshold = cfg.GapReportThreshold
	}

	// Enumerations: unknown values fall back.
	switch cfg.InjectionChannel {
	case DocNoteInjectionAddition, DocNoteInjectionInstructions, DocNoteInjectionBoth:
		out.InjectionChannel = cfg.InjectionChannel
	}
	switch cfg.PanelScope {
	case DocNotePanelScopePage, DocNotePanelScopeKB:
		out.PanelScope = cfg.PanelScope
	}

	return out
}

// appendDocNoteUnique appends a value to a slice unless it is already
// present. The types package has no shared helper for plain string slices
// (the one that exists works on StringArray), and this is the only place
// that needs it.
func appendDocNoteUnique(values []string, value string) []string {
	for _, v := range values {
		if v == value {
			return values
		}
	}
	return append(values, value)
}

// normalizeDocNoteKinds keeps only known kinds and falls back to the
// supplied default when nothing valid remains.
func normalizeDocNoteKinds(raw []string, fallback []string) []string {
	out := make([]string, 0, len(raw))
	for _, r := range raw {
		r = strings.ToLower(strings.TrimSpace(r))
		switch r {
		case DocNoteKindComment, DocNoteKindCorrection, DocNoteKindFact, DocNoteKindQuestion:
			out = appendDocNoteUnique(out, r)
		}
	}
	if len(out) == 0 {
		return fallback
	}
	return out
}

// normalizeDocNoteTargets keeps only known promotion targets.
func normalizeDocNoteTargets(raw []string, fallback []string) []string {
	out := make([]string, 0, len(raw))
	for _, r := range raw {
		r = strings.ToLower(strings.TrimSpace(r))
		switch r {
		case DocNoteTargetKnowledge, DocNoteTargetWikiPage:
			out = appendDocNoteUnique(out, r)
		}
	}
	if len(out) == 0 {
		return fallback
	}
	return out
}

// IsKindAllowed reports whether the given annotation kind may be created
// under this configuration.
func (c *DocNoteConfig) IsKindAllowed(kind string) bool {
	if c == nil {
		return true
	}
	kind = strings.ToLower(strings.TrimSpace(kind))
	if kind == "" {
		kind = DocNoteKindComment
	}
	if len(c.AllowedKinds) == 0 {
		return true
	}
	return containsWikiString(c.AllowedKinds, kind)
}

// IsKindPromotable reports whether the given annotation kind may be
// promoted into the corpus under this configuration.
func (c *DocNoteConfig) IsKindPromotable(kind string) bool {
	if c == nil {
		return false
	}
	kind = strings.ToLower(strings.TrimSpace(kind))
	if len(c.PromoteAllowedKinds) == 0 {
		return kind == DocNoteKindCorrection || kind == DocNoteKindFact
	}
	return containsWikiString(c.PromoteAllowedKinds, kind)
}

// AllowsPromotionTarget reports whether a promotion may land on the given
// target type.
func (c *DocNoteConfig) AllowsPromotionTarget(targetType string) bool {
	if c == nil {
		return false
	}
	if len(c.PromoteTargets) == 0 {
		return true
	}
	return containsWikiString(c.PromoteTargets, strings.ToLower(strings.TrimSpace(targetType)))
}

// InjectionChannelFlags tells which injection channels this configuration
// enables.
func (c *DocNoteConfig) InjectionChannelFlags() (useAddition bool, useInstructions bool) {
	if c == nil {
		return false, false
	}
	switch c.InjectionChannel {
	case DocNoteInjectionAddition:
		return true, false
	case DocNoteInjectionInstructions:
		return false, true
	case DocNoteInjectionBoth:
		return true, true
	default:
		return false, false
	}
}
