package contract

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"testing"
)

// TestDataHubConsumerDeclaresAltDataHubProvider pins ADR-001092:
// search-indexer's DataHubService consumer pact must declare Provider
// "alt-data-hub", not "alt-backend".
func TestDataHubConsumerDeclaresAltDataHubProvider(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "datahub_consumer_test.go", nil, 0)
	if err != nil {
		t.Fatalf("parse datahub_consumer_test.go: %v", err)
	}

	consts := collectStringConsts(file)

	var found int
	ast.Inspect(file, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		sel, ok := lit.Type.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "MockHTTPProviderConfig" {
			return true
		}
		found++
		var gotConsumer, gotProvider string
		for _, elt := range lit.Elts {
			kv, ok := elt.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			key, ok := kv.Key.(*ast.Ident)
			if !ok {
				continue
			}
			val := resolveStringExpr(kv.Value, consts)
			switch key.Name {
			case "Consumer":
				gotConsumer = val
			case "Provider":
				gotProvider = val
			}
		}
		if gotConsumer != "search-indexer" {
			t.Errorf("MockHTTPProviderConfig.Consumer = %q, want %q", gotConsumer, "search-indexer")
		}
		if gotProvider != "alt-data-hub" {
			t.Errorf("MockHTTPProviderConfig.Provider = %q, want %q (ADR-001092)", gotProvider, "alt-data-hub")
		}
		return true
	})

	if found == 0 {
		t.Fatal("expected at least one consumer.MockHTTPProviderConfig in datahub_consumer_test.go")
	}
}

func collectStringConsts(file *ast.File) map[string]string {
	consts := make(map[string]string)
	for _, decl := range file.Decls {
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
				if s := resolveStringExpr(vs.Values[i], consts); s != "" {
					consts[name.Name] = s
				}
			}
		}
	}
	return consts
}

func resolveStringExpr(expr ast.Expr, consts map[string]string) string {
	switch v := expr.(type) {
	case *ast.BasicLit:
		if v.Kind == token.STRING {
			s, err := strconv.Unquote(v.Value)
			if err == nil {
				return s
			}
		}
	case *ast.Ident:
		return consts[v.Name]
	}
	return ""
}
