package types

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The "documented but never produced" defect has recurred three times in this
// repository (max_pages_per_ingest, chunk_type='wiki_page', and the removed
// entity/relationship chunk types). Each time it took a full-repo grep plus
// git archaeology to find, because the constant, the docs and the consumer
// all existed — only the producer was missing.
//
// This test guards the family: every chunk type that is consumed must also be
// produced somewhere in the tree, unless it is explicitly listed as
// intentionally producerless below.
//
// A producer is a struct literal that assigns the type, e.g.
// `ChunkType: types.ChunkTypeText`. A consumer is any other reference.
func TestChunkTypesHaveProducersOrAreDeclaredProducerless(t *testing.T) {
	// Chunk types that are deliberately producerless, with the reason.
	producerless := map[ChunkType]string{
		// Wiki serves "browse + Agent" (product decision D1, 2026-11-20) and
		// is not part of the recall surface. The constant and its only
		// consumer (the rerank weight) are kept as the landing spot for the
		// day wiki pages are indexed again.
		ChunkTypeWikiPage: "Wiki serves browse + Agent; not in the recall surface (D1)",
	}

	producers, consumers := scanChunkTypeUsage(t)

	for chunkType, refs := range consumers {
		if reason, ok := producerless[chunkType]; ok {
			if _, hasProducer := producers[chunkType]; hasProducer {
				t.Errorf("chunk type %q is declared producerless but has a producer: %s",
					chunkType, reason)
			}
			continue
		}
		if _, hasProducer := producers[chunkType]; !hasProducer {
			t.Errorf("chunk type %q has consumers but no producer: %v\n"+
				"Either produce it, or declare it producerless with a reason "+
				"(a documented feature that nothing creates is a dead feature)",
				chunkType, refs)
		}
	}
}

// scanChunkTypeUsage walks the module's Go sources and classifies every
// reference to a chunk-type constant as either a producer (a struct literal
// that assigns the type) or a consumer (any other use).
//
// It parses the sources rather than matching text: the difference between a
// declaration (`ChunkTypeText ChunkType = "text"`) and a use
// (`[]types.ChunkTypeText{...}`) is not something a regular expression can
// tell reliably.
func scanChunkTypeUsage(t *testing.T) (map[ChunkType][]string, map[ChunkType][]string) {
	t.Helper()

	root := moduleRoot(t)
	producers := map[ChunkType][]string{}
	consumers := map[ChunkType][]string{}

	fset := token.NewFileSet()
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			base := info.Name()
			if base == ".git" || base == "node_modules" || base == "vendor" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			rel = path
		}
		file, parseErr := parser.ParseFile(fset, path, nil, 0)
		if parseErr != nil {
			// A file that does not parse cannot be classified; skip it
			// rather than reporting a false violation.
			t.Logf("skipping unparsable file %s: %v", rel, parseErr)
			return nil
		}
		collectChunkTypeRefs(file, rel, producers, consumers)
		return nil
	})
	if err != nil {
		t.Fatalf("scanning sources: %v", err)
	}
	return producers, consumers
}

// collectChunkTypeRefs classifies the chunk-type references in one file.
func collectChunkTypeRefs(
	file *ast.File,
	rel string,
	producers, consumers map[ChunkType][]string,
) {
	// Constants declared in this file are definitions, not uses.
	declared := map[string]bool{}
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			vspec, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for _, name := range vspec.Names {
				declared[name.Name] = true
			}
		}
	}

	// Producer sites are keyed struct fields named "ChunkType" whose value
	// mentions a chunk-type constant. Record the referenced selector nodes so
	// the consumer pass can skip them.
	producerNodes := map[ast.Node]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		kv, ok := n.(*ast.KeyValueExpr)
		if !ok {
			return true
		}
		key, ok := kv.Key.(*ast.Ident)
		if !ok || key.Name != "ChunkType" {
			return true
		}
		sel := chunkTypeSelector(kv.Value)
		if sel == nil {
			return true
		}
		producerNodes[sel] = true
		producers[chunkTypeConst(sel.Sel.Name)] = append(
			producers[chunkTypeConst(sel.Sel.Name)], rel)
		return true
	})

	ast.Inspect(file, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		ident, ok := sel.X.(*ast.Ident)
		if !ok || ident.Name != "types" {
			return true
		}
		name := sel.Sel.Name
		// "ChunkType" on its own is the type, not a constant.
		if name == "ChunkType" || !strings.HasPrefix(name, "ChunkType") {
			return true
		}
		if producerNodes[sel] {
			return true
		}
		// A declaration of a constant of this name is not a use.
		if declared[name] {
			return true
		}
		ct := chunkTypeConst(name)
		consumers[ct] = append(consumers[ct], rel)
		return true
	})
}

// chunkTypeSelector returns the chunk-type selector inside an expression,
// looking through a conversion such as `string(types.ChunkTypeWebSearch)`.
func chunkTypeSelector(expr ast.Expr) *ast.SelectorExpr {
	switch v := expr.(type) {
	case *ast.SelectorExpr:
		if ident, ok := v.X.(*ast.Ident); ok &&
			ident.Name == "types" && strings.HasPrefix(v.Sel.Name, "ChunkType") {
			return v
		}
	case *ast.CallExpr:
		// A conversion: string(types.ChunkTypeX)
		for _, arg := range v.Args {
			if sel := chunkTypeSelector(arg); sel != nil {
				return sel
			}
		}
	}
	return nil
}

// chunkTypeConst maps a Go constant name back to its chunk-type value.
func chunkTypeConst(name string) ChunkType {
	switch name {
	case "ChunkTypeText":
		return ChunkTypeText
	case "ChunkTypeParentText":
		return ChunkTypeParentText
	case "ChunkTypeImageOCR":
		return ChunkTypeImageOCR
	case "ChunkTypeImageCaption":
		return ChunkTypeImageCaption
	case "ChunkTypeSummary":
		return ChunkTypeSummary
	case "ChunkTypeFAQ":
		return ChunkTypeFAQ
	case "ChunkTypeWebSearch":
		return ChunkTypeWebSearch
	case "ChunkTypeTableSummary":
		return ChunkTypeTableSummary
	case "ChunkTypeTableColumn":
		return ChunkTypeTableColumn
	case "ChunkTypeWikiPage":
		return ChunkTypeWikiPage
	}
	return ChunkType(name)
}

// moduleRoot returns the directory holding the module's go.mod.
func moduleRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate the test source")
	}
	dir := filepath.Dir(file)
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("cannot locate go.mod")
		}
		dir = parent
	}
}
