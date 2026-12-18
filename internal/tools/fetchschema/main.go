// fetchschema introspects a Suwayomi server's GraphQL schema and writes the SDL used by genqlient.
// Suwayomi's introspection query does not require login. Rerun this after upgrading the server:
//
//	go run ./internal/tools/fetchschema -url https://your-server.example
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/formatter"
	"github.com/vektah/gqlparser/v2/parser"
)

// Include deprecated input fields and arguments. Some server input types only have deprecated fields (for example, maxUpdates).
// Default introspection drops those fields, leaving empty input types that cannot form a valid schema.
const introspectionQuery = `query {
  __schema {
    queryType { name }
    mutationType { name }
    subscriptionType { name }
    types { ...FullType }
    directives {
      name description isRepeatable locations
      args(includeDeprecated: true) { ...InputValue }
    }
  }
}
fragment FullType on __Type {
  kind name description specifiedByURL
  fields(includeDeprecated: true) {
    name description isDeprecated deprecationReason
    args(includeDeprecated: true) { ...InputValue }
    type { ...TypeRef }
  }
  inputFields(includeDeprecated: true) { ...InputValue }
  interfaces { ...TypeRef }
  enumValues(includeDeprecated: true) { name description isDeprecated deprecationReason }
  possibleTypes { ...TypeRef }
}
fragment InputValue on __InputValue {
  name description defaultValue isDeprecated deprecationReason
  type { ...TypeRef }
}
fragment TypeRef on __Type {
  kind name
  ofType { kind name ofType { kind name ofType { kind name ofType { kind name ofType { kind name ofType { kind name } } } } } }
}`

type typeRef struct {
	Kind   string   `json:"kind"`
	Name   string   `json:"name"`
	OfType *typeRef `json:"ofType"`
}

type inputValue struct {
	Name              string  `json:"name"`
	Description       string  `json:"description"`
	DefaultValue      *string `json:"defaultValue"`
	IsDeprecated      bool    `json:"isDeprecated"`
	DeprecationReason string  `json:"deprecationReason"`
	Type              typeRef `json:"type"`
}

type field struct {
	Name              string       `json:"name"`
	Description       string       `json:"description"`
	IsDeprecated      bool         `json:"isDeprecated"`
	DeprecationReason string       `json:"deprecationReason"`
	Args              []inputValue `json:"args"`
	Type              typeRef      `json:"type"`
}

type enumValue struct {
	Name              string `json:"name"`
	Description       string `json:"description"`
	IsDeprecated      bool   `json:"isDeprecated"`
	DeprecationReason string `json:"deprecationReason"`
}

type fullType struct {
	Kind           string       `json:"kind"`
	Name           string       `json:"name"`
	Description    string       `json:"description"`
	SpecifiedByURL string       `json:"specifiedByURL"`
	Fields         []field      `json:"fields"`
	InputFields    []inputValue `json:"inputFields"`
	Interfaces     []typeRef    `json:"interfaces"`
	EnumValues     []enumValue  `json:"enumValues"`
	PossibleTypes  []typeRef    `json:"possibleTypes"`
}

type directive struct {
	Name         string       `json:"name"`
	Description  string       `json:"description"`
	IsRepeatable bool         `json:"isRepeatable"`
	Locations    []string     `json:"locations"`
	Args         []inputValue `json:"args"`
}

type schema struct {
	QueryType        *struct{ Name string } `json:"queryType"`
	MutationType     *struct{ Name string } `json:"mutationType"`
	SubscriptionType *struct{ Name string } `json:"subscriptionType"`
	Types            []fullType             `json:"types"`
	Directives       []directive            `json:"directives"`
}

func main() {
	url := flag.String("url", "", "server URL, for example https://example.com")
	out := flag.String("out", "internal/suwayomi/schema.graphql", "output SDL file")
	flag.Parse()
	if *url == "" {
		log.Fatal("the -url flag is required")
	}
	endpoint := strings.TrimRight(*url, "/") + "/api/graphql"

	s, err := fetch(endpoint)
	if err != nil {
		log.Fatal(err)
	}
	sdl := printSDL(s)
	// Use the same gqlparser as genqlient to validate and format the output.
	if _, err := gqlparser.LoadSchema(&ast.Source{Name: *out, Input: sdl}); err != nil {
		log.Fatalf("generated schema is invalid: %v", err)
	}
	parsed, err := parser.ParseSchema(&ast.Source{Name: *out, Input: sdl})
	if err != nil {
		log.Fatal(err)
	}
	var buf bytes.Buffer
	buf.WriteString("# 由 internal/tools/fetchschema 从服务端内省得到，不要手改。\n\n")
	formatter.NewFormatter(&buf, formatter.WithIndent("  ")).FormatSchemaDocument(parsed)
	if err := os.WriteFile(*out, buf.Bytes(), 0o644); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("Fetched GraphQL schema from %s and wrote it to %s\n", endpoint, *out)
}

func fetch(endpoint string) (*schema, error) {
	body, _ := json.Marshal(map[string]string{"query": introspectionQuery})
	req, err := http.NewRequest("POST", endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GraphQL introspection request failed: %s", res.Status)
	}
	var r struct {
		Data struct {
			Schema schema `json:"__schema"`
		} `json:"data"`
		Errors []struct{ Message string } `json:"errors"`
	}
	if err := json.NewDecoder(res.Body).Decode(&r); err != nil {
		return nil, err
	}
	if len(r.Errors) > 0 {
		return nil, fmt.Errorf("GraphQL introspection returned an error: %s", r.Errors[0].Message)
	}
	return &r.Data.Schema, nil
}

var builtinScalars = []string{"String", "Int", "Float", "Boolean", "ID"}
var builtinDirectives = []string{"skip", "include", "deprecated", "specifiedBy", "oneOf"}

func printSDL(s *schema) string {
	var b strings.Builder
	if s.QueryType != nil && (s.QueryType.Name != "Query" ||
		(s.MutationType != nil && s.MutationType.Name != "Mutation") ||
		(s.SubscriptionType != nil && s.SubscriptionType.Name != "Subscription")) {
		b.WriteString("schema {\n  query: " + s.QueryType.Name + "\n")
		if s.MutationType != nil {
			b.WriteString("  mutation: " + s.MutationType.Name + "\n")
		}
		if s.SubscriptionType != nil {
			b.WriteString("  subscription: " + s.SubscriptionType.Name + "\n")
		}
		b.WriteString("}\n\n")
	}
	for _, d := range s.Directives {
		if slices.Contains(builtinDirectives, d.Name) {
			continue
		}
		desc(&b, "", d.Description)
		b.WriteString("directive @" + d.Name + args(d.Args))
		if d.IsRepeatable {
			b.WriteString(" repeatable")
		}
		b.WriteString(" on " + strings.Join(d.Locations, " | ") + "\n\n")
	}
	for _, t := range s.Types {
		if strings.HasPrefix(t.Name, "__") || slices.Contains(builtinScalars, t.Name) {
			continue
		}
		desc(&b, "", t.Description)
		switch t.Kind {
		case "SCALAR":
			b.WriteString("scalar " + t.Name)
			if t.SpecifiedByURL != "" {
				b.WriteString(" @specifiedBy(url: " + quote(t.SpecifiedByURL) + ")")
			}
			b.WriteString("\n")
		case "OBJECT", "INTERFACE":
			kw := "type "
			if t.Kind == "INTERFACE" {
				kw = "interface "
			}
			b.WriteString(kw + t.Name + implements(t.Interfaces) + " {\n")
			for _, f := range t.Fields {
				desc(&b, "  ", f.Description)
				b.WriteString("  " + f.Name + args(f.Args) + ": " + typeString(f.Type) + deprecated(f.IsDeprecated, f.DeprecationReason) + "\n")
			}
			b.WriteString("}\n")
		case "UNION":
			names := make([]string, len(t.PossibleTypes))
			for i, p := range t.PossibleTypes {
				names[i] = p.Name
			}
			b.WriteString("union " + t.Name + " = " + strings.Join(names, " | ") + "\n")
		case "ENUM":
			b.WriteString("enum " + t.Name + " {\n")
			for _, v := range t.EnumValues {
				desc(&b, "  ", v.Description)
				b.WriteString("  " + v.Name + deprecated(v.IsDeprecated, v.DeprecationReason) + "\n")
			}
			b.WriteString("}\n")
		case "INPUT_OBJECT":
			b.WriteString("input " + t.Name + " {\n")
			for _, f := range t.InputFields {
				desc(&b, "  ", f.Description)
				b.WriteString("  " + inputValueString(f) + "\n")
			}
			b.WriteString("}\n")
		}
		b.WriteString("\n")
	}
	return b.String()
}

func implements(refs []typeRef) string {
	if len(refs) == 0 {
		return ""
	}
	names := make([]string, len(refs))
	for i, r := range refs {
		names[i] = r.Name
	}
	return " implements " + strings.Join(names, " & ")
}

func args(vs []inputValue) string {
	if len(vs) == 0 {
		return ""
	}
	parts := make([]string, len(vs))
	for i, v := range vs {
		parts[i] = inputValueString(v)
	}
	return "(" + strings.Join(parts, ", ") + ")"
}

func inputValueString(v inputValue) string {
	s := v.Name + ": " + typeString(v.Type)
	if v.DefaultValue != nil {
		s += " = " + *v.DefaultValue
	}
	return s + deprecated(v.IsDeprecated, v.DeprecationReason)
}

func typeString(t typeRef) string {
	switch t.Kind {
	case "NON_NULL":
		return typeString(*t.OfType) + "!"
	case "LIST":
		return "[" + typeString(*t.OfType) + "]"
	}
	return t.Name
}

func deprecated(is bool, reason string) string {
	if !is {
		return ""
	}
	if reason == "" {
		return " @deprecated"
	}
	return " @deprecated(reason: " + quote(reason) + ")"
}

func desc(b *strings.Builder, indent, d string) {
	if d == "" {
		return
	}
	b.WriteString(indent + quote(d) + "\n")
}

func quote(s string) string {
	q, _ := json.Marshal(s)
	return string(q)
}
