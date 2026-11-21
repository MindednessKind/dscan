package extract

import (
	"strings"
	"testing"
)

const swaggerJSON = `{
  "openapi": "3.0.0",
  "info": {"title": "Demo", "version": "1.2"},
  "servers": [{"url": "/api"}],
  "paths": {
    "/users": {
      "get": {
        "summary": "List users",
        "operationId": "listUsers",
        "tags": ["users"],
        "parameters": [{"name": "page", "in": "query"}]
      }
    },
    "/orders": {
      "post": {"summary": "Create order"}
    }
  }
}`

func TestParseSwaggerJSON(t *testing.T) {
	doc, err := ParseSwagger([]byte(swaggerJSON), "https://example.com/v3/api-docs")
	if err != nil {
		t.Fatal(err)
	}
	if doc.Title != "Demo" || doc.BasePath != "/api" {
		t.Fatalf("unexpected meta: %+v", doc)
	}
	if len(doc.Endpoints) != 2 {
		t.Fatalf("unexpected endpoints: %+v", doc.Endpoints)
	}
	ep := doc.Endpoints[0]
	if ep.Path != "/api/orders" || ep.Method != "POST" {
		t.Fatalf("unexpected first endpoint: %+v", ep)
	}
	second := doc.Endpoints[1]
	if second.Path != "/api/users" || second.Method != "GET" || second.Summary != "List users" {
		t.Fatalf("unexpected second endpoint: %+v", second)
	}
	if len(second.Params) != 1 || second.Params[0] != "page" {
		t.Fatalf("unexpected params: %+v", second.Params)
	}
}

func TestParseSwaggerYAML(t *testing.T) {
	yamlDoc := strings.TrimSpace(`
swagger: "2.0"
info:
  title: Y
  version: "1"
basePath: /v1
paths:
  /pets:
    get:
      summary: list pets
  /pets/{id}:
    delete:
      operationId: deletePet
`)
	doc, err := ParseSwagger([]byte(yamlDoc), "https://example.com/swagger.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if doc.BasePath != "/v1" || len(doc.Endpoints) != 2 {
		t.Fatalf("unexpected doc: %+v", doc)
	}
	if doc.Endpoints[0].Path != "/v1/pets" || doc.Endpoints[0].Method != "GET" {
		t.Fatalf("unexpected endpoint: %+v", doc.Endpoints[0])
	}
	if doc.Endpoints[1].Path != "/v1/pets/{id}" || doc.Endpoints[1].Method != "DELETE" {
		t.Fatalf("unexpected endpoint: %+v", doc.Endpoints[1])
	}
}

func TestParseSwaggerRejectsNonDoc(t *testing.T) {
	if _, err := ParseSwagger([]byte("<html><body>hi</body></html>"), "x"); err == nil {
		t.Fatal("expected error for HTML")
	}
	if _, err := ParseSwagger([]byte(`{"hello":"world"}`), "x"); err == nil {
		t.Fatal("expected error for unrelated JSON")
	}
}

func TestSwaggerFollowURLs(t *testing.T) {
	arr := SwaggerFollowURLs([]byte(`[{"name":"v2","url":"/v2/api-docs","swaggerVersion":"2.0"}]`))
	if len(arr) != 1 || arr[0] != "/v2/api-docs" {
		t.Fatalf("unexpected resources: %#v", arr)
	}
	cfg := SwaggerFollowURLs([]byte(`{"configUrl":"/v3/api-docs/swagger-config","urls":[{"url":"/v3/api-docs/default"}]}`))
	if len(cfg) != 2 {
		t.Fatalf("unexpected config urls: %#v", cfg)
	}
}
