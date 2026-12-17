package suwayomi

import (
	"os"
	"sync"
	"testing"

	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"
)

var settingsTestSchema = sync.OnceValues(func() (*ast.Schema, error) {
	data, err := os.ReadFile("schema.graphql")
	if err != nil {
		return nil, err
	}
	return gqlparser.LoadSchema(&ast.Source{Name: "schema.graphql", Input: string(data)})
})

func checkSettingsTestOperation(t *testing.T, name, query string) {
	t.Helper()
	schema, err := settingsTestSchema()
	if err != nil {
		t.Errorf("Could not read the local GraphQL schema: %v", err)
		return
	}
	doc, errs := gqlparser.LoadQuery(schema, query)
	if len(errs) != 0 {
		t.Errorf("%s does not match the local GraphQL schema: %v", name, errs)
		return
	}
	if doc.Operations.ForName(name) == nil {
		t.Errorf("Query does not contain operation %s", name)
	}
}
