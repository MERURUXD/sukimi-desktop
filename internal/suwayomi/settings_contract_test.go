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
		t.Errorf("无法读取本地 GraphQL schema：%v", err)
		return
	}
	doc, errs := gqlparser.LoadQuery(schema, query)
	if len(errs) != 0 {
		t.Errorf("%s 与本地 GraphQL schema 不符：%v", name, errs)
		return
	}
	if doc.Operations.ForName(name) == nil {
		t.Errorf("查询缺少对应的操作 %s", name)
	}
}
