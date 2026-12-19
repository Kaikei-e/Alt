package contract

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

type dataHubVerification struct {
	funcName     string
	consumer     string
	provider     string
	pactFile     string
	stateStrings map[string]bool
}

// TestAltDataHubProviderVerificationCoversMigratedConsumers pins ADR-001092:
// scripts/pact-check.sh selects alt-data-hub provider tests with `-run DataHubContract`,
// so every DataHubService consumer — including the four migrated from alt-backend
// (pre-processor, recap-worker, search-indexer, tag-generator) — must be verified
// by a TestVerify*DataHubContract function naming provider "alt-data-hub" and its
// `<consumer>-alt-data-hub.json` pact file.
func TestAltDataHubProviderVerificationCoversMigratedConsumers(t *testing.T) {
	files, err := filepath.Glob("*_test.go")
	if err != nil {
		t.Fatalf("glob test files: %v", err)
	}

	fset := token.NewFileSet()
	parsed := make([]*ast.File, 0, len(files))
	consts := make(map[string]string)

	for _, name := range files {
		if name == "datahub_provider_wiring_test.go" {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		parsed = append(parsed, f)
		collectPackageStringConsts(f, consts)
	}

	byConsumer := make(map[string]dataHubVerification)
	for _, f := range parsed {
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			if !strings.HasPrefix(fn.Name.Name, "TestVerify") || !strings.Contains(fn.Name.Name, "DataHubContract") {
				continue
			}
			v := inspectDataHubVerifyFunc(fn, consts)
			if v.consumer != "" {
				byConsumer[v.consumer] = v
			}
		}
	}

	expectedConsumers := []struct {
		consumer       string
		wantPactFile   string
		requiredStates []string
	}{
		{
			consumer:     "pre-processor",
			wantPactFile: "pre-processor-alt-data-hub.json",
		},
		{
			consumer:     "recap-worker",
			wantPactFile: "recap-worker-alt-data-hub.json",
			requiredStates: []string{
				"alt-data-hub accepts notification enqueues",
				"articles exist in the recap window",
				"tags exist for the requested articles",
				"feeds exist in the window",
				"the feed window limit is eight days",
			},
		},
		{
			consumer:     "search-indexer",
			wantPactFile: "search-indexer-alt-data-hub.json",
		},
		{
			consumer:     "tag-generator",
			wantPactFile: "tag-generator-alt-data-hub.json",
		},
		// Existing alt-data-hub consumers must stay covered too.
		{consumer: "alt-backend", wantPactFile: "alt-backend-alt-data-hub.json"},
		{consumer: "alt-harvester", wantPactFile: "alt-harvester-alt-data-hub.json"},
		{consumer: "rag-orchestrator", wantPactFile: "rag-orchestrator-alt-data-hub.json"},
		{consumer: "acolyte-orchestrator", wantPactFile: "acolyte-orchestrator-alt-data-hub.json"},
	}

	for _, tc := range expectedConsumers {
		t.Run(tc.consumer, func(t *testing.T) {
			v, ok := byConsumer[tc.consumer]
			if !ok {
				t.Fatalf("no TestVerify*DataHubContract function verifies consumer %q against alt-data-hub (ADR-001092)", tc.consumer)
			}
			if v.provider != "alt-data-hub" {
				t.Errorf("%s: provider = %q, want %q", v.funcName, v.provider, "alt-data-hub")
			}
			if v.pactFile != tc.wantPactFile {
				t.Errorf("%s: pactFile = %q, want %q", v.funcName, v.pactFile, tc.wantPactFile)
			}
			for _, st := range tc.requiredStates {
				if !v.stateStrings[st] {
					t.Errorf("%s: missing provider state %q for migrated DataHubService interaction", v.funcName, st)
				}
			}
		})
	}
}

func collectPackageStringConsts(f *ast.File, out map[string]string) {
	for _, decl := range f.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, name := range vs.Names {
				if i >= len(vs.Values) {
					continue
				}
				if s := resolveConstString(vs.Values[i], out); s != "" {
					out[name.Name] = s
				}
			}
		}
	}
}

func resolveConstString(expr ast.Expr, consts map[string]string) string {
	switch v := expr.(type) {
	case *ast.BasicLit:
		if v.Kind == token.STRING {
			if s, err := strconv.Unquote(v.Value); err == nil {
				return s
			}
		}
	case *ast.Ident:
		return consts[v.Name]
	}
	return ""
}

func inspectDataHubVerifyFunc(fn *ast.FuncDecl, consts map[string]string) dataHubVerification {
	v := dataHubVerification{
		funcName:     fn.Name.Name,
		stateStrings: make(map[string]bool),
	}

	ast.Inspect(fn.Body, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.CallExpr:
			if ident, ok := node.Fun.(*ast.Ident); ok && ident.Name == "verifyConsumer" && len(node.Args) >= 4 {
				v.consumer = resolveConstString(node.Args[1], consts)
				v.provider = resolveConstString(node.Args[2], consts)
				v.pactFile = extractPactBasename(node.Args[3], consts)
			}
		case *ast.CompositeLit:
			if sel, ok := node.Type.(*ast.SelectorExpr); ok && sel.Sel.Name == "VerifyRequest" {
				for _, elt := range node.Elts {
					kv, ok := elt.(*ast.KeyValueExpr)
					if !ok {
						continue
					}
					key, ok := kv.Key.(*ast.Ident)
					if !ok {
						continue
					}
					switch key.Name {
					case "Provider":
						v.provider = resolveConstString(kv.Value, consts)
					case "FilterConsumers":
						if sliceLit, ok := kv.Value.(*ast.CompositeLit); ok && len(sliceLit.Elts) == 1 {
							v.consumer = resolveConstString(sliceLit.Elts[0], consts)
						}
					}
				}
			}
		case *ast.BasicLit:
			if node.Kind == token.STRING {
				if s, err := strconv.Unquote(node.Value); err == nil {
					v.stateStrings[s] = true
				}
			}
		}
		return true
	})

	return v
}

func extractPactBasename(expr ast.Expr, consts map[string]string) string {
	if s := resolveConstString(expr, consts); s != "" {
		return filepath.Base(s)
	}
	if call, ok := expr.(*ast.CallExpr); ok && len(call.Args) > 0 {
		last := call.Args[len(call.Args)-1]
		if s := resolveConstString(last, consts); s != "" {
			return filepath.Base(s)
		}
	}
	return ""
}
