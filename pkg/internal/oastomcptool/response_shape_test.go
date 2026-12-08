package oastomcptool

import (
	"fmt"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/nonchan7720/manifold/pkg/internal/resultshape"
	"github.com/stretchr/testify/require"
)

func TestResponseShape(t *testing.T) {
	const spec = `{"openapi":"3.0.0","info":{"title":"t","version":"1"},"paths":{
	  "/pet":{"get":{"responses":{"200":{"description":"ok","content":{"application/json":{"schema":{"$ref":"#/components/schemas/Pet"}}}}}}},
	  "/pets":{"get":{"responses":{"200":{"description":"ok","content":{"application/json":{"schema":{"type":"array","items":{"$ref":"#/components/schemas/Pet"}}}}}}}},
	  "/page":{"get":{"responses":{"200":{"description":"ok","content":{"application/json":{"schema":{"type":"object","properties":{
	    "total":{"type":"integer"},"items":{"type":"array","items":{"$ref":"#/components/schemas/Pet"}}}}}}}}}},
	  "/employee":{"get":{"responses":{"200":{"description":"ok","content":{"application/json":{"schema":{"$ref":"#/components/schemas/Employee"}}}}}}},
	  "/either":{"get":{"responses":{"200":{"description":"ok","content":{"application/json":{"schema":{
	    "oneOf":[{"$ref":"#/components/schemas/Category"},{"type":"object","properties":{"error":{"type":"string"}}}]}}}}}}},
	  "/merged":{"get":{"responses":{"200":{"description":"ok","content":{"application/json":{"schema":{"allOf":[
	    {"type":"object","properties":{"user":{"type":"object","properties":{"id":{"type":"integer"}}}}},
	    {"type":"object","properties":{"user":{"type":"object","properties":{"email":{"type":"string"}}}}},
	    {"$ref":"#/components/schemas/Category"},{"$ref":"#/components/schemas/Category"}]}}}}}}},
	  "/range":{"get":{"responses":{
	    "2XX":{"description":"ok","content":{"application/json":{"schema":{"type":"object","properties":{"ranged":{"type":"string"}}}}}},
	    "default":{"description":"error","content":{"application/json":{"schema":{"type":"object","properties":{"error":{"type":"string"}}}}}}}}},
	  "/account":{"get":{"responses":{"200":{"description":"ok","content":{"application/json":{"schema":{"type":"object","properties":{
	    "id":{"type":"integer"},
	    "password":{"type":"string","writeOnly":true},
	    "secret":{"allOf":[{"$ref":"#/components/schemas/Secret"}]},
	    "token":{"allOf":[{"allOf":[{"type":"string","writeOnly":true}]}]},
	    "maybe":{"anyOf":[{"type":"string","writeOnly":true},{"type":"string"}]},
	    "tags":{"type":"array","properties":{"bogus":{"type":"string"}},"items":{"type":"object","properties":{"name":{"type":"string"}}}},
	    "note":{"type":"string","properties":{"bogus":{"type":"string"}}}}}}}}}}},
	  "/statuses":{"post":{"responses":{
	    "400":{"description":"bad","content":{"application/json":{"schema":{"type":"object","properties":{"error":{"type":"string"}}}}}},
	    "202":{"description":"accepted","content":{"application/json":{"schema":{"type":"object","properties":{"job":{"type":"string"}}}}}},
	    "201":{"description":"created","content":{"application/json":{"schema":{"type":"object","properties":{"id":{"type":"integer"}}}}}},
	    "200":{"description":"no body"}}}},
	  "/media":{"get":{"responses":{"200":{"description":"ok","content":{
	    "application/vnd.b+json":{"schema":{"type":"object","properties":{"b":{"type":"string"}}}},
	    "application/vnd.a+json":{"schema":{"type":"object","properties":{"a":{"type":"string"}}}},
	    "text/plain":{"schema":{"type":"string"}},
	    "application/json; charset=utf-8":{"schema":{"type":"object","properties":{"plain":{"type":"string"}}}}}}}}},
	  "/hal":{"get":{"responses":{"200":{"description":"ok","content":{
	    "application/hal+json":{"schema":{"type":"array","items":{"type":"object","properties":{"id":{"type":"integer"}}}}}}}}}},
	  "/text":{"get":{"responses":{"200":{"description":"ok","content":{"text/plain":{"schema":{"type":"string"}}}}}}},
	  "/error-only":{"get":{"responses":{"404":{"description":"nope","content":{"application/json":{"schema":{"type":"object","properties":{"error":{"type":"string"}}}}}}}}},
	  "/scalar":{"get":{"responses":{"200":{"description":"ok","content":{"application/json":{"schema":{"type":"string"}}}}}}}
	},"components":{"schemas":{
	  "Pet":{"type":"object","properties":{
	    "id":{"type":"integer"},"name":{"type":"string"},
	    "category":{"$ref":"#/components/schemas/Category"},
	    "photoUrls":{"type":"array","items":{"type":"string"}},
	    "tags":{"type":"array","items":{"type":"object","properties":{"id":{"type":"integer"},"name":{"type":"string"}}}},
	    "parent":{"$ref":"#/components/schemas/Pet"}}},
	  "Category":{"type":"object","properties":{"id":{"type":"integer"},"name":{"type":"string"}}},
	  "Person":{"type":"object","properties":{"name":{"type":"string"}}},
	  "Secret":{"type":"string","writeOnly":true},
	  "Employee":{"allOf":[{"$ref":"#/components/schemas/Person"}],"type":"object","properties":{
	    "manager":{"$ref":"#/components/schemas/Person"},
	    "reports":{"type":"array","items":{"$ref":"#/components/schemas/Employee"}}}}
	}}}`
	doc, err := openapi3.NewLoader().LoadFromData([]byte(spec))
	require.NoError(t, err)

	const pet = "category{id, name}, id, name, parent{...}, photoUrls[], tags[]{id, name}"
	tests := []struct {
		name      string
		path      string
		method    string
		want      string
		mediaType string
	}{
		{"a referenced object, with a recursive field", "/pet", "GET", pet, "application/json"},
		{"an array of objects", "/pets", "GET", "[]{" + pet + "}", "application/json"},
		{
			"an object with a list",
			"/page",
			"GET",
			"items[]{" + pet + "}, total",
			"application/json",
		},
		{
			"allOf is read with the schema's own fields",
			"/employee", "GET", "manager{name}, name, reports[]{...}", "application/json",
		},
		{
			"oneOf branches are read together",
			"/either",
			"GET",
			"error, id, name",
			"application/json",
		},
		{
			"a 2XX range is read when no status is listed",
			"/range",
			"GET",
			"ranged",
			"application/json",
		},
		{
			"write-only properties are not listed, and type decides between properties and items",
			"/account",
			"GET",
			"id, maybe, note, tags[]{name}",
			"application/json",
		},
		{
			"a property declared in several allOf branches is read from all of them",
			"/merged",
			"GET",
			"id, name, user{email, id}",
			"application/json",
		},
		{"the lowest 2xx with a JSON body", "/statuses", "POST", "id", "application/json"},
		{
			"application/json is preferred over +json",
			"/media", "GET", "plain", "application/json; charset=utf-8",
		},
		{"+json alone", "/hal", "GET", "[]{id}", "application/hal+json"},
		{"a JSON scalar has no fields", "/scalar", "GET", "", "application/json"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			shape, mediaType, ok := ResponseShape(doc.Paths.Find(tt.path).GetOperation(tt.method))
			require.True(t, ok)
			require.Equal(t, tt.want, shape.Describe(1<<20))
			require.Equal(t, tt.mediaType, mediaType)
		})
	}

	for _, path := range []string{"/text", "/error-only"} {
		_, _, ok := ResponseShape(doc.Paths.Find(path).Get)
		require.False(t, ok, path)
	}
	_, _, ok := ResponseShape(nil)
	require.False(t, ok)
	_, _, ok = ResponseShape(&openapi3.Operation{})
	require.False(t, ok)
}

// writeOnly を確かめる数には、中身の無い枝も数える。数えないと、長い allOf を多くの
// プロパティが共有する spec で、プロパティごとに枝をすべて走査する。
func TestResponseSchema_WriteOnlyBudgetCountsEveryBranch(t *testing.T) {
	writeOnlyBranch := &openapi3.SchemaRef{Value: &openapi3.Schema{WriteOnly: true}}
	behind := func(fillers int) *openapi3.SchemaRef {
		branches := make(openapi3.SchemaRefs, fillers, fillers+1)
		return &openapi3.SchemaRef{
			Value: &openapi3.Schema{AllOf: append(branches, writeOnlyBranch)},
		}
	}
	// プロパティのスキーマ自身で 1 個、中身の無い枝で fillers 個を数える。
	s := responseSchema{schema: &openapi3.Schema{Properties: openapi3.Schemas{
		"near": behind(resultshape.MaxWriteOnlySchemas - 2),
		"far":  behind(resultshape.MaxWriteOnlySchemas - 1),
	}}}
	require.Equal(t, []string{"far"}, s.Properties())

	// 100 万個の枝を持つ allOf を 2000 個のプロパティが共有していても、プロパティごとに
	// 読むのは上限まで（上限で止まらないと、20 億回の走査になる）。
	wide := &openapi3.SchemaRef{
		Value: &openapi3.Schema{AllOf: make(openapi3.SchemaRefs, 1_000_000)},
	}
	props := make(openapi3.Schemas, 2000)
	for i := range 2000 {
		props[fmt.Sprintf("p%04d", i)] = wide
	}
	start := time.Now()
	names := responseSchema{schema: &openapi3.Schema{Properties: props}}.Properties()
	require.Len(t, names, 2000)
	require.Less(t, time.Since(start), time.Second)
}

func TestResponseShapeSwagger(t *testing.T) {
	const spec = `{"swagger":"2.0","info":{"title":"t","version":"1"},"produces":["application/json"],"paths":{
	  "/pet":{"get":{"responses":{"200":{"description":"ok","schema":{"$ref":"#/definitions/Pet"}}}}},
	  "/pets":{"get":{"responses":{"200":{"description":"ok","schema":{"type":"array","items":{"$ref":"#/definitions/Pet"}}}}}},
	  "/employee":{"get":{"responses":{"200":{"description":"ok","schema":{"$ref":"#/definitions/Employee"}}}}},
	  "/statuses":{"post":{"responses":{
	    "default":{"description":"error","schema":{"type":"object","properties":{"error":{"type":"string"}}}},
	    "201":{"description":"created","schema":{"type":"object","properties":{"id":{"type":"integer"}}}},
	    "200":{"description":"no body"}}}},
	  "/hal":{"get":{"produces":["text/plain","application/hal+json"],"responses":{"200":{"description":"ok","schema":{"type":"object","properties":{"id":{"type":"integer"}}}}}}},
	  "/xml":{"get":{"produces":["application/xml"],"responses":{"200":{"description":"ok","schema":{"$ref":"#/definitions/Pet"}}}}},
	  "/file":{"get":{"responses":{"200":{"description":"ok","schema":{"type":"file"}}}}},
	  "/missing":{"get":{"responses":{"200":{"description":"ok","schema":{"$ref":"#/definitions/Nope"}}}}}
	},"definitions":{
	  "Pet":{"type":"object","properties":{
	    "id":{"type":"integer"},"name":{"type":"string"},
	    "category":{"$ref":"#/definitions/Category"},
	    "tags":{"type":"array","items":{"type":"object","properties":{"name":{"type":"string"}}}},
	    "parent":{"$ref":"#/definitions/Pet"}}},
	  "Category":{"type":"object","properties":{"id":{"type":"integer"},"name":{"type":"string"}}},
	  "Person":{"type":"object","properties":{"name":{"type":"string"}}},
	  "Employee":{"allOf":[{"$ref":"#/definitions/Person"},{"type":"object","properties":{
	    "manager":{"$ref":"#/definitions/Person"},
	    "reports":{"type":"array","items":{"$ref":"#/definitions/Employee"}}}}]}
	}}`
	doc, err := ParseSwaggerSpec(t.Context(), []byte(spec))
	require.NoError(t, err)

	const pet = "category{id, name}, id, name, parent{...}, tags[]{name}"
	tests := []struct {
		name      string
		path      string
		method    string
		want      string
		mediaType string
	}{
		{"a referenced object, with a recursive field", "/pet", "GET", pet, "application/json"},
		{"an array of objects", "/pets", "GET", "[]{" + pet + "}", "application/json"},
		{
			"allOf is read with the schema's own fields",
			"/employee", "GET", "manager{name}, name, reports[]{...}", "application/json",
		},
		{"the lowest 2xx with a schema", "/statuses", "POST", "id", "application/json"},
		{"the operation's produces", "/hal", "GET", "id", "application/hal+json"},
		{"a file has no fields", "/file", "GET", "", "application/json"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			operation := doc.Paths[tt.path].GetOperation(tt.method)
			shape, mediaType, ok := ResponseShapeSwagger(operation, doc)
			require.True(t, ok)
			require.Equal(t, tt.want, shape.Describe(1<<20))
			require.Equal(t, tt.mediaType, mediaType)
		})
	}

	for _, path := range []string{"/xml", "/missing"} {
		_, _, ok := ResponseShapeSwagger(doc.Paths[path].Get, doc)
		require.False(t, ok, path)
	}
	_, _, ok := ResponseShapeSwagger(nil, doc)
	require.False(t, ok)

	// produces がどこにも無ければ、JSON で返るものとして読む。
	doc.Produces = nil
	shape, mediaType, ok := ResponseShapeSwagger(doc.Paths["/pet"].Get, doc)
	require.True(t, ok)
	require.Equal(t, pet, shape.Describe(1<<20))
	require.Equal(t, "application/json", mediaType)
}
